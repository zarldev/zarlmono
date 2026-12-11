package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

var (
	ErrLibraryLoading      = errors.New("loading saved playlists…")
	ErrLibraryNotConnected = errors.New("connect or unlock via m menu to load saved playlists")
)

type Engine interface {
	Connect(context.Context, string, func(music.AuthCode)) error
	Snapshot() music.Playback
	Play(context.Context, music.Track) error
	Pause(context.Context) error
	Resume(context.Context) error
	Seek(context.Context, int64) error
	SetVolume(context.Context, int) error
	Resolve(context.Context, string) (music.Playlist, error)
	Close() error
}

type Service struct {
	ctx                     context.Context
	cancel                  context.CancelFunc
	engine                  Engine
	store                   *library.Store
	dir                     string
	mu                      sync.Mutex
	commands                sync.Mutex
	lyricsOffsetPublication sync.Mutex
	account                 string
	coordinator             *library.Coordinator
	closed                  bool
	libraryAPI              music.LibraryProvider
	keyring                 music.SecretStore
	sessionStatus           string
	tracks                  []music.Track
	index                   int
	additions               []music.Track
	history                 []music.Track
	shuffle                 bool
	repeat                  string
	wanted                  bool
	lastError               string
	done                    chan struct{}
	closeOnce               sync.Once
	closeErr                error
	catalogMu               sync.Mutex
	catalogWG               sync.WaitGroup
	catalogActive           bool
	catalogClosed           bool
	catalogRetry            time.Time
	catalogError            error
	savedMu                 sync.Mutex
	savedWG                 sync.WaitGroup
	savedClosed             bool
	playbackMetadata        chan playbackMetadata
	lyricsMu                sync.Mutex
	lyricsFallback          lyricsFallbackProvider
	lyricsFallbackAdmission chan struct{} // owned by Get workers; guarded by lyricsMu
	savedActive             map[string]bool
	savedRetry              map[string]time.Time
	savedError              map[string]error
	savedDenied             map[string]bool
	savedForce              map[string]bool
	albumMu                 sync.Mutex
	resourceOrder           []string
	resourceResults         map[string]music.Result
	operations              *operations.Manager
	flights                 *ResourceFlights
	trackDetails            map[string]music.TrackDetails
	metadataGate            chan struct{}
	artMu                   sync.Mutex
	record                  *logState
	artStore                *assets.Store
}

func New(ctx context.Context, store *library.Store, engine Engine, dir, account string) *Service {
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{ctx: ctx, cancel: cancel, store: store, engine: engine, dir: dir, account: account, index: -1, repeat: repeatOff, done: make(chan struct{}), metadataGate: make(chan struct{}, 1), operations: operations.New(ctx, 64)}
	s.flights = NewResourceFlights(ctx, store, s.operations, s.cacheIdentity)
	if resolver, ok := engine.(interface {
		SetTrackResolver(func(context.Context, []string) ([]music.Track, error)) error
	}); ok {
		_ = resolver.SetTrackResolver(s.resolveTrackBatch)
	}
	if account != "" {
		s.coordinator = library.NewCoordinatorWithManager(ctx, s.operations, store, engine, account)
	}
	go s.monitor()
	s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: componentLocal, Operation: "lifecycle", Message: "application service started"}, "")
	return s
}

func LastAccount(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "account.json"))
	if err != nil {
		return ""
	}
	var record struct {
		Account string `json:"account"`
	}
	if json.Unmarshal(data, &record) != nil {
		return ""
	}
	return record.Account
}

func (s *Service) Connect(ctx context.Context, pass string, code func(music.AuthCode)) error {
	s.commands.Lock()
	defer s.commands.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer func() { stop(); cancel() }()
	if err := s.commandContextErr(ctx); err != nil {
		return err
	}
	if state := s.engine.Snapshot(); state.Ready && state.Account != "" {
		return nil
	}
	if err := s.commandContextErr(ctx); err != nil {
		return err
	}
	if err := s.engine.Connect(ctx, pass, code); err != nil {
		return err
	}
	if err := s.commandContextErr(ctx); err != nil {
		return err
	}
	if err := s.finishConnection(); err != nil {
		return err
	}
	s.mu.Lock()
	backend := s.keyring
	s.sessionStatus = ""
	s.mu.Unlock()
	if backend != nil && !s.PasswordlessSession() && pass != "" {
		if err := backend.Store(ctx, s.dir, pass); err != nil {
			s.mu.Lock()
			s.sessionStatus = "Connected, but desktop keyring could not save the session unlock. Use m → Connect playback to unlock next time."
			s.mu.Unlock()
		}
	}
	return nil
}

// commandContextErr checks shutdown even if the caller's context is still live.
func (s *Service) commandContextErr(ctx context.Context) error {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return context.Canceled
	}
	return ctx.Err()
}

// finishConnection is called with commands held after the engine has verified identity.
func (s *Service) finishConnection() error {
	if err := s.commandContextErr(s.ctx); err != nil {
		return err
	}
	state := s.engine.Snapshot()
	account := state.Account
	if !state.Ready || account == "" {
		return errors.New("playback connected without a verified account identity")
	}
	s.mu.Lock()
	old := s.coordinator
	s.coordinator = nil
	s.mu.Unlock()
	if old != nil {
		if err := old.Close(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return context.Canceled
	}
	s.account = account
	s.coordinator = library.NewCoordinatorWithManager(s.ctx, s.operations, s.store, s.engine, account)
	s.tracks = nil
	s.additions = nil
	s.history = nil
	s.index = -1
	s.wanted = false
	s.lastError = ""
	s.trackDetails = nil
	s.mu.Unlock()
	data, _ := json.Marshal(struct {
		Account string `json:"account"`
	}{account})
	return writePrivate(filepath.Join(s.dir, "account.json"), data)
}

func (s *Service) resolveLibrary(ctx context.Context) ([]music.Playlist, error) {
	ctx, release, err := s.metadataReadContext(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if account == "" {
		return nil, ErrLibraryNotConnected
	}
	snapshots, err := s.store.List(ctx, account)
	if err != nil {
		return nil, err
	}
	catalog, checked, err := s.store.Catalog(ctx, account)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, p := range snapshots {
		seen[p.ID] = true
	}
	for _, p := range catalog {
		if !seen[p.ID] {
			snapshots = append(snapshots, p)
		}
	}
	if time.Since(checked) >= 30*time.Minute {
		s.discover(account)
	}
	s.catalogMu.Lock()
	failed := s.catalogError
	active := s.catalogActive
	s.catalogMu.Unlock()
	if len(snapshots) == 0 {
		if !s.engine.Snapshot().Ready {
			return nil, ErrLibraryNotConnected
		}
		if active {
			return nil, ErrLibraryLoading
		}
		if failed != nil {
			return nil, failed
		}
		if checked.IsZero() {
			return nil, ErrLibraryLoading
		}
	}
	return snapshots, nil
}
func (s *Service) resolveContext(ctx context.Context, input string, force bool) (music.Playlist, error) {
	id, err := CanonicalURI(input)
	if err != nil {
		return music.Playlist{}, err
	}
	s.mu.Lock()
	coord := s.coordinator
	s.mu.Unlock()
	if coord == nil {
		return music.Playlist{}, errors.New("use m → Connect playback before opening new Spotify content")
	}
	return coord.Open(ctx, id, force)
}
func (s *Service) Play(ctx context.Context, tracks []music.Track, index int) error {
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	return s.playResolved(ctx, tracks, index, account)
}

// playResolved binds a resolved context to the account captured before resolution.
func (s *Service) playResolved(ctx context.Context, tracks []music.Track, index int, expectedAccount string) error {
	if index < 0 || index >= len(tracks) {
		return errors.New("no playable track selected")
	}
	copyTracks := music.CloneTracks(tracks)
	s.commands.Lock()
	defer s.commands.Unlock()
	if err := s.commandContextErr(ctx); err != nil {
		return err
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	state := s.engine.Snapshot()
	if expectedAccount == "" || account != expectedAccount || !state.Ready || state.Account != expectedAccount {
		return ErrLibraryNotConnected
	}
	if err := s.playAndRemember(ctx, copyTracks[index]); err != nil {
		return err
	}
	s.mu.Lock()
	s.tracks = copyTracks
	s.index = index
	s.wanted = true
	s.lastError = ""
	s.history = nil
	s.mu.Unlock()
	s.rememberPlaybackSelection()
	return nil
}
func (s *Service) Snapshot() music.Playback {
	state := s.engine.Snapshot()
	state.Track = music.CloneTrack(state.Track)
	state.Details = nil // engine-owned details are never exposed by reference
	state.Spectrum = append([]float64(nil), state.Spectrum...)
	s.mu.Lock()
	defer s.mu.Unlock()
	state.Queue = music.CloneTracks(s.additions)
	state.Shuffle = s.shuffle
	state.Repeat = s.repeat
	if s.lastError != "" {
		state.Error = s.lastError
	}
	if state.Track.URI != "" {
		if details, ok := s.trackDetails[s.account+"|"+state.Track.URI]; ok {
			detailsCopy := details.Clone()
			state.Details = &detailsCopy
		}
	}
	return state
}
func (s *Service) Action(ctx context.Context, action music.Action) error {
	s.commands.Lock()
	defer s.commands.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	state := s.engine.Snapshot()
	switch action.Kind {
	case "toggle", "pause", "resume":
		if action.Kind == "pause" && !state.Playing || action.Kind == "resume" && state.Playing {
			return nil
		}
		if state.Playing {
			if err := s.engine.Pause(ctx); err != nil {
				return err
			}
			s.mu.Lock()
			s.wanted = false
			s.mu.Unlock()
			return nil
		}
		if state.Ended && state.Track.URI != "" {
			if err := s.playAndRemember(ctx, state.Track); err != nil {
				return err
			}
		} else if err := s.engine.Resume(ctx); err != nil {
			return err
		}
		s.mu.Lock()
		s.wanted = true
		s.mu.Unlock()
		return nil
	case "next":
		return s.advanceLocked(ctx, false)
	case "previous":
		if state.PositionMS > 3000 {
			return s.engine.Seek(ctx, 0)
		}
		return s.advanceLocked(ctx, true)
	case "seek":
		position := action.Value
		if position < 0 {
			position = 0
		}
		if state.Track.DurationMS > 0 && position > state.Track.DurationMS {
			position = state.Track.DurationMS
		}
		return s.engine.Seek(ctx, position)
	case "volume":
		return s.engine.SetVolume(ctx, max(0, min(100, int(action.Value))))
	case "enqueue", "play-next":
		if action.Track.URI == "" {
			return errors.New("no track selected")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.additions) >= 1000 {
			return errors.New("queue limit reached")
		}
		if action.Kind == "play-next" {
			s.additions = append([]music.Track{action.Track}, s.additions...)
		} else {
			s.additions = append(s.additions, action.Track)
		}
		return nil
	case "remove-queued":
		s.mu.Lock()
		defer s.mu.Unlock()
		index := int(action.Value)
		if index < 0 || index >= len(s.additions) {
			return errors.New("queue entry not found")
		}
		s.additions = append(s.additions[:index], s.additions[index+1:]...)
		return nil
	case "clear-queue":
		s.mu.Lock()
		s.additions = nil
		s.mu.Unlock()
		return nil
	case "shuffle":
		s.mu.Lock()
		s.shuffle = !s.shuffle
		s.mu.Unlock()
		return nil
	case "repeat":
		s.mu.Lock()
		switch s.repeat {
		case repeatOff:
			s.repeat = contextName
		case contextName:
			s.repeat = "one"
		default:
			s.repeat = repeatOff
		}
		s.mu.Unlock()
		return nil
	case "weekly", "ordinary":
		if action.Track.URI == "" {
			return errors.New("open a playlist before changing its refresh policy")
		}
		s.mu.Lock()
		account := s.account
		s.mu.Unlock()
		return s.store.MarkWeekly(ctx, account, action.Track.URI, action.Kind == "weekly")
	case "like":
		return errors.New("liking requires a library write grant; this first player slice does not request one")
	case "output":
		return errors.New("this slice uses the default PulseAudio output; remote device transfer is not enabled")
	default:
		return fmt.Errorf("unknown player action %q", action.Kind)
	}
}
func (s *Service) advanceLocked(ctx context.Context, previous bool) error {
	s.mu.Lock()
	oldIndex := s.index
	oldQueued := append([]music.Track(nil), s.additions...)
	oldHistory := append([]music.Track(nil), s.history...)
	var target music.Track
	current := s.engine.Snapshot().Track
	switch {
	case previous && len(s.history) > 0:
		target = s.history[len(s.history)-1]
		s.history = s.history[:len(s.history)-1]
		for i := s.index - 1; i >= 0; i-- {
			if s.tracks[i].URI == target.URI {
				s.index = i
				break
			}
		}
	case !previous && len(s.additions) > 0:
		target = s.additions[0]
		s.additions = s.additions[1:]
	case len(s.tracks) > 0:
		next := s.index + 1
		if previous {
			next = s.index - 1
		}
		if s.shuffle && !previous {
			choice, err := rand.Int(rand.Reader, big.NewInt(int64(len(s.tracks))))
			if err != nil {
				s.mu.Unlock()
				return fmt.Errorf("choose shuffled track: %w", err)
			}
			next = int(choice.Int64())
		}
		if next < 0 {
			next = 0
		}
		if next >= len(s.tracks) && s.repeat == contextName {
			next = 0
		}
		if next >= len(s.tracks) {
			s.wanted = false
			s.mu.Unlock()
			return s.engine.Pause(ctx)
		}
		s.index = next
		target = s.tracks[next]
	default:
		s.mu.Unlock()
		return errors.New("queue is empty; open a track or playlist with o")
	}
	s.mu.Unlock()
	if err := s.playAndRemember(ctx, target); err != nil {
		s.mu.Lock()
		s.index = oldIndex
		s.additions = oldQueued
		s.history = oldHistory
		s.lastError = err.Error()
		s.wanted = false
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	if !previous && current.URI != "" {
		s.history = append(s.history, current)
		if len(s.history) > 100 {
			s.history = s.history[len(s.history)-100:]
		}
	}
	s.wanted = true
	s.lastError = ""
	s.mu.Unlock()
	s.rememberPlaybackSelection()
	return nil
}
func (s *Service) monitor() {
	defer close(s.done)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var handled uint64
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			state := s.engine.Snapshot()
			if !state.Ended || state.Generation == handled {
				continue
			}
			s.commands.Lock()
			s.mu.Lock()
			wanted := s.wanted
			repeat := s.repeat
			s.mu.Unlock()
			if wanted {
				handled = state.Generation
				var err error
				if repeat == "one" {
					err = s.playAndRemember(s.ctx, state.Track)
				} else {
					err = s.advanceLocked(s.ctx, false)
				}
				if err != nil {
					s.mu.Lock()
					s.lastError = err.Error()
					s.wanted = false
					s.mu.Unlock()
				}
			}
			s.commands.Unlock()
		}
	}
}
func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: componentLocal, Operation: "lifecycle", Message: "application service stopping"}, "")
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.catalogMu.Lock()
		s.catalogClosed = true
		s.catalogMu.Unlock()
		s.savedMu.Lock()
		s.savedClosed = true
		s.savedMu.Unlock()
		s.cancel()
		// Cancel provider work and join every managed operation before closing stores.
		// Interrupt native operations first, since some providers require Close to unblock.
		s.closeErr = errors.Join(s.closeErr, s.engine.Close())
		s.flights.Close()
		s.commands.Lock()
		s.mu.Lock()
		coord := s.coordinator
		s.coordinator = nil
		s.mu.Unlock()
		s.commands.Unlock()
		if coord != nil {
			s.closeErr = errors.Join(s.closeErr, coord.Close())
		}
		s.artMu.Lock()
		artStore := s.artStore
		s.artMu.Unlock()
		if artStore != nil {
			artStore.Close()
		}
		s.catalogWG.Wait()
		// Saved discovery workers and synchronous discography calls own in-flight Access calls.
		s.savedWG.Wait()
		s.mu.Lock()
		access := s.libraryAPI
		s.libraryAPI = nil
		s.mu.Unlock()
		if access != nil {
			s.closeErr = errors.Join(s.closeErr, access.Close())
		}
		<-s.done
	})
	return s.closeErr
}

func CanonicalURI(input string) (string, error) {
	input = strings.TrimSpace(input)
	if u, err := url.Parse(input); err == nil && u.Scheme == "https" && u.Hostname() == "open.spotify.com" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) > 2 && strings.HasPrefix(parts[0], "intl-") {
			parts = parts[1:]
		}
		if len(parts) == 2 {
			input = "spotify:" + parts[0] + ":" + parts[1]
		}
	}
	parts := strings.Split(input, ":")
	if len(parts) != 3 || parts[0] != sourceSpotify || (parts[1] != "track" && parts[1] != "playlist" && parts[1] != "album") {
		return "", errors.New("enter a Spotify track, album or playlist URI/link")
	}
	if len(parts[2]) != 22 {
		return "", errors.New("invalid Spotify identifier")
	}
	for _, c := range parts[2] {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return "", errors.New("invalid Spotify identifier")
		}
	}
	return input, nil
}
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Discovery refreshes only the saved-playlist metadata index, not every playlist.
func (s *Service) discover(account string) {
	provider, ok := s.engine.(interface {
		Discover(context.Context) ([]music.Playlist, error)
	})
	if !ok {
		return
	}
	state := s.engine.Snapshot()
	if !state.Ready || state.Account != account {
		return
	}
	s.catalogMu.Lock()
	if s.catalogClosed || time.Now().Before(s.catalogRetry) {
		s.catalogMu.Unlock()
		return
	}
	lease, acquireErr := s.operations.Acquire(s.ctx, "playlist-index\x00"+account, operations.Policy{Budget: 30 * time.Second}, true, func(ctx context.Context) error {
		lists, err := provider.Discover(ctx)
		if err == nil && s.engine.Snapshot().Account != account {
			err = errors.New("account changed during library discovery")
		}
		if err == nil {
			err = s.store.PutCatalog(ctx, account, lists, time.Now().UTC())
		}
		if errors.Is(context.Cause(ctx), operations.ErrBudgetExceeded) && (err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			err = operations.ErrBudgetExceeded
		}
		s.catalogMu.Lock()
		s.catalogActive = false
		s.catalogError = err
		if err != nil && !errors.Is(err, context.Canceled) {
			s.catalogRetry = time.Now().Add(time.Minute)
		} else {
			s.catalogRetry = time.Time{}
		}
		s.catalogMu.Unlock()
		s.invalidateResult(account, music.COLLECTION, savedEntityKind)
		return err
	})
	if acquireErr != nil {
		if errors.Is(acquireErr, operations.ErrQueueFull) {
			s.catalogError = errors.New("retrieval queue busy")
			s.catalogRetry = time.Now().Add(time.Second)
		}
		s.catalogMu.Unlock()
		return
	}
	s.catalogActive = true
	s.catalogMu.Unlock()
	lease.Release()
}
