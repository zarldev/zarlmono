// Package playback embeds the low-level Spotify session and foreground local audio player.
package playback

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/ap"
	"github.com/devgianlu/go-librespot/player"
	devices "github.com/devgianlu/go-librespot/proto/spotify/connectstate/devices"
	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"github.com/devgianlu/go-librespot/session"
	"github.com/devgianlu/go-librespot/spclient"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var errNotConnected = errors.New("player not connected")

// Engine owns one session and one local PulseAudio output. A zero-connection Engine has no active resources.
type Engine struct {
	dir             string
	op              sync.Mutex
	meta            sync.Mutex
	run             context.Context
	mu              sync.RWMutex
	cancel          context.CancelFunc
	closed          bool
	forceAuth       bool
	credentialStore *SessionStore
	state           music.Playback
	session         *session.Session
	player          *player.Player
	done            chan struct{}
	stop            chan struct{}
	client          *http.Client
	trackResolver   func(context.Context, []string) ([]music.Track, error)
	country         string
	volumes         chan float32
	packets         <-chan ap.Packet
	monitor         *PlaybackMonitor
}

func New(dir string) *Engine { return &Engine{dir: dir, state: music.Playback{Volume: 50}} }
func (e *Engine) Snapshot() music.Playback {
	e.mu.RLock()
	snapshot := e.state
	p := e.player
	monitor := e.monitor
	e.mu.RUnlock()
	if p != nil && snapshot.Ready {
		snapshot.PositionMS = p.PositionMs()
	}
	return monitor.Snapshot(snapshot)
}
func (e *Engine) Connect(ctx context.Context, passphrase string, onCode func(music.AuthCode)) error {
	return e.connect(ctx, passphrase, onCode, false, false, "")
}

// Restore uses only existing encrypted credentials; it can never initiate pairing.
func (e *Engine) Restore(ctx context.Context, passphrase string) error {
	return e.connect(ctx, passphrase, nil, true, false, "")
}

func (e *Engine) connect(ctx context.Context, passphrase string, onCode func(music.AuthCode), restoreOnly, automatic bool, expectedAccount string) error {
	if !e.PasswordlessSession() && passphrase == "" {
		return errors.New("passphrase required")
	}
	e.op.Lock()
	defer e.op.Unlock()
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("engine closed")
	}
	if e.session != nil {
		e.mu.Unlock()
		return nil
	}
	run, cancel := context.WithCancel(context.Background())
	stopCaller := context.AfterFunc(ctx, cancel)
	e.cancel = cancel
	e.run = run
	e.mu.Unlock()
	defer func() {
		stopCaller()
		e.mu.Lock()
		if e.session == nil {
			e.cancel = nil
			cancel()
		}
		e.mu.Unlock()
	}()
	deviceID, err := readDeviceID(e.dir)
	if err != nil {
		return err
	}
	opts := &session.Options{Log: &librespot.NullLogger{}, DeviceType: devices.DeviceType_COMPUTER, DeviceId: deviceID}
	e.mu.RLock()
	forceAuth := e.forceAuth
	e.mu.RUnlock()
	var saved storedSession
	if automatic && forceAuth {
		return ErrManualAuthorizationRequired
	}
	if e.PasswordlessSession() {
		if forceAuth && !restoreOnly {
			err = os.ErrNotExist // explicit reauthorization may replace a locked session
		} else {
			saved, err = e.credentialStore.Load(ctx, deviceID)
		}
		choice, choiceErr := e.credentialStore.Choose(saved, err, restoreOnly, forceAuth, expectedAccount)
		if choiceErr != nil {
			clear(saved.Data)
			return choiceErr
		}
		switch choice {
		case SessionSkip:
			clear(saved.Data)
			return nil
		case SessionStored:
			opts.Credentials = session.StoredCredentials{Username: saved.Username, Data: saved.Data}
			defer clear(saved.Data)
		case SessionPair:
			clear(saved.Data)
			opts.Credentials = devicePairCredentials(onCode)
		}
	} else {
		saved, err = NewLegacyCredentialStore(e.dir).Load(passphrase)
		if restoreOnly && (err != nil || forceAuth) {
			clear(saved.Data)
			return errors.New("stored session could not be unlocked; connect manually")
		}
		switch {
		case err == nil && !forceAuth:
			if saved.DeviceID != deviceID {
				clear(saved.Data)
				return errors.New("stored device identity mismatch")
			}
			opts.Credentials = session.StoredCredentials{Username: saved.Username, Data: saved.Data}
			defer clear(saved.Data)
		case forceAuth || errors.Is(err, os.ErrNotExist):
			clear(saved.Data)
			opts.Credentials = devicePairCredentials(onCode)
		default:
			return fmt.Errorf("stored credentials unavailable: %w", err)
		}
	}
	base := http.DefaultTransport
	if transport, ok := base.(*http.Transport); ok {
		base = transport.Clone()
	}
	transport := NewOwnedCooldownTransport(run, base, e.dir)
	client := &http.Client{Timeout: 30 * time.Second, Transport: transport}
	opts.Client = client
	s, err := session.NewSessionFromOptions(run, opts)
	if err != nil {
		return errors.New("spotify connection failed (check network, credentials, or pairing)")
	}
	// The AP's authenticated username is authoritative for both persistence and display.
	creds := CaptureSessionCredentials(s.Username(), s.StoredCredentials(), deviceID)
	defer clear(creds.Data)
	if err = run.Err(); err != nil {
		s.Close()
		return err
	}
	if e.PasswordlessSession() {
		err = e.credentialStore.Persist(run, creds)
		if err != nil {
			s.Close()
			return err
		}
	} else if err = NewLegacyCredentialStore(e.dir).Save(passphrase, creds); err != nil {
		s.Close()
		return fmt.Errorf("persist encrypted credentials: %w", err)
	}
	volumeUpdates := make(chan float32, 1)
	countryPackets := s.Accesspoint().Receive(ap.PacketTypeCountryCode)
	native := &player.Options{Log: &librespot.NullLogger{}, Spclient: s.Spclient(), AudioKey: s.AudioKey(), Events: s.Events(), AudioBackend: "pulseaudio", VolumeUpdate: volumeUpdates, CountryCode: func() string { e.mu.RLock(); defer e.mu.RUnlock(); return e.country }}
	p, err := player.NewPlayer(native)
	if err != nil {
		s.Close()
		return fmt.Errorf("local audio: %w", err)
	}
	done := make(chan struct{})
	stop := make(chan struct{})
	e.mu.Lock()
	if e.closed || run.Err() != nil {
		e.mu.Unlock()
		// Drain while Stop sends its final event; own and join the temporary drainer.
		drainStop := make(chan struct{})
		drainDone := make(chan struct{})
		go func() {
			defer close(drainDone)
			for {
				select {
				case <-drainStop:
					return
				case <-p.Receive():
				}
			}
		}()
		p.Stop()
		p.Close()
		close(drainStop)
		<-drainDone
		s.Close()
		cancel()
		return errors.New("connection cancelled")
	}
	e.session = s
	e.player = p
	e.monitor = NewPlaybackMonitor(run)
	e.client = client
	e.done = done
	e.stop = stop
	e.volumes = volumeUpdates
	e.packets = countryPackets
	e.forceAuth = false
	e.state.Ready = true
	e.state.Account = s.Username()
	e.state.Error = ""
	volume := e.state.Volume
	e.mu.Unlock()
	p.SetVolume(uint32(max(0, min(volume, 100)) * player.MaxStateVolume / 100))
	go e.drain(p, stop, done)
	return nil
}
func readDeviceID(dir string) (string, error) {
	file := filepath.Join(dir, "device-id")
	raw, err := os.ReadFile(file)
	if err == nil {
		v := strings.TrimSpace(string(raw))
		b, e := hex.DecodeString(v)
		if e != nil || len(b) != 20 {
			return "", errors.New("invalid device identity")
		}
		return v, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	b := make([]byte, 20)
	if _, err = rand.Read(b); err != nil {
		return "", err
	}
	v := hex.EncodeToString(b)
	if err = atomicSecret(dir, "device-id", []byte(v)); err != nil {
		return "", err
	}
	return v, nil
}
func (e *Engine) drain(p *player.Player, stop <-chan struct{}, done chan struct{}) {
	defer close(done)
	e.mu.RLock()
	volumes := e.volumes
	packets := e.packets
	e.mu.RUnlock()
	for {
		select {
		case <-stop:
			return
		case value := <-volumes:
			e.mu.Lock()
			e.state.Volume = max(0, min(100, int(value*100+0.5)))
			e.mu.Unlock()
		case packet, ok := <-packets:
			if !ok {
				packets = nil
				continue
			}
			if packet.Type == ap.PacketTypeCountryCode {
				e.mu.Lock()
				e.country = string(packet.Payload)
				e.mu.Unlock()
			}
		case ev, ok := <-p.Receive():
			if !ok {
				return
			}
			e.mu.Lock()
			if e.player == p && ev.StreamGen == e.state.Generation {
				switch ev.Type {
				case player.EventTypeNotPlaying:
					e.state.Playing = false
					e.state.Ended = true
					if e.monitor != nil {
						e.monitor.Reset()
					}
				case player.EventTypeStop, player.EventTypePause:
					e.state.Playing = false
					if e.monitor != nil {
						e.monitor.Reset()
					}
				case player.EventTypePlay, player.EventTypeResume:
					e.state.Playing = true
				}
				if ev.Err != nil {
					e.state.Error = "audio output stopped"
				}
			}
			e.mu.Unlock()
		}
	}
}
func (e *Engine) lockedPlayer(ctx context.Context) (*player.Player, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return nil, errors.New("engine closed")
	}
	if e.player == nil {
		return nil, errNotConnected
	}
	return e.player, nil
}
func (e *Engine) Play(ctx context.Context, track music.Track) error {
	track = music.CloneTrack(track)
	id, err := trackID(track.URI)
	if err != nil {
		return err
	}
	e.op.Lock()
	defer e.op.Unlock()
	p, err := e.lockedPlayer(ctx)
	if err != nil {
		return err
	}
	e.mu.RLock()
	client := e.client
	monitor := e.monitor
	e.mu.RUnlock()
	stream, err := p.NewStream(ctx, client, *id, 160, 0)
	if err != nil {
		return fmt.Errorf("load track: %w", err)
	}
	if err = ctx.Err(); err != nil {
		disposeSource(stream.Source)
		return err
	}
	source := stream.Source
	if monitor != nil {
		source = monitor.Wrap(source, int(stream.SampleRate), player.Channels)
	}
	if err = p.SetPrimaryStream(source, false, true); err != nil {
		disposeSource(source)
		return fmt.Errorf("start track: %w", err)
	}
	if stream.Media != nil && stream.Media.IsTrack() {
		track = TrackFromMetadata(track.URI, stream.Media.Track())
		track.MetadataCheckedAt = time.Now().UTC()
	}
	e.mu.Lock()
	e.state.Track = track
	e.state.Generation = p.StreamGen()
	e.state.Ended = false
	e.state.PositionMS = 0
	e.state.Playing = true
	e.state.Error = ""
	e.mu.Unlock()
	return nil
}
func disposeSource(source librespot.AudioSource) {
	if c, ok := source.(io.Closer); ok {
		_ = c.Close()
	}
}
func trackID(uri string) (*librespot.SpotifyId, error) {
	id, err := librespot.SpotifyIdFromUri(uri)
	if err != nil || id.Type() != librespot.SpotifyIdTypeTrack {
		return nil, errors.New("invalid Spotify track URI")
	}
	return id, nil
}
func (e *Engine) Pause(ctx context.Context) error  { return e.control(ctx, false) }
func (e *Engine) Resume(ctx context.Context) error { return e.control(ctx, true) }
func (e *Engine) control(ctx context.Context, resume bool) error {
	e.op.Lock()
	defer e.op.Unlock()
	p, err := e.lockedPlayer(ctx)
	if err != nil {
		return err
	}
	e.mu.RLock()
	monitor := e.monitor
	e.mu.RUnlock()
	if monitor != nil {
		monitor.Reset()
	}
	if resume {
		err = p.Play()
	} else {
		err = p.Pause()
	}
	if err == nil {
		e.mu.Lock()
		e.state.Playing = resume
		e.mu.Unlock()
	}
	return err
}
func (e *Engine) Seek(ctx context.Context, pos int64) error {
	if pos < 0 {
		return errors.New("negative seek position")
	}
	e.op.Lock()
	defer e.op.Unlock()
	p, err := e.lockedPlayer(ctx)
	if err != nil {
		return err
	}
	e.mu.RLock()
	duration := e.state.Track.DurationMS
	monitor := e.monitor
	e.mu.RUnlock()
	if duration > 0 && pos > duration {
		return errors.New("seek beyond track duration")
	}
	if monitor != nil {
		monitor.Reset()
	}
	if err = p.SeekMs(pos); err != nil {
		return err
	}
	e.mu.Lock()
	e.state.PositionMS = pos
	e.mu.Unlock()
	return nil
}
func (e *Engine) SetVolume(ctx context.Context, volume int) error {
	if volume < 0 || volume > 100 {
		return errors.New("volume must be 0..100")
	}
	e.op.Lock()
	defer e.op.Unlock()
	p, err := e.lockedPlayer(ctx)
	if err != nil {
		return err
	}
	p.SetVolume(uint32(volume * player.MaxStateVolume / 100))
	e.mu.Lock()
	e.state.Volume = volume
	e.mu.Unlock()
	return nil
}
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	if e.cancel != nil {
		e.cancel()
	}
	e.mu.Unlock()
	e.op.Lock()
	defer e.op.Unlock()
	e.mu.Lock()
	p, s, done, stop, client := e.player, e.session, e.done, e.stop, e.client
	monitor := e.monitor
	e.monitor = nil
	e.player = nil
	e.session = nil
	e.done = nil
	e.stop = nil
	e.state.Ready = false
	e.state.Playing = false
	e.state.Ended = false
	e.mu.Unlock()
	if monitor != nil {
		defer monitor.Close()
	}
	if p != nil {
		p.Stop()
		p.Close()
		close(stop)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			if s != nil {
				s.Close()
			}
			return errors.New("audio event drain timed out")
		}
	}
	if s != nil {
		s.Close()
	}
	if client != nil {
		client.CloseIdleConnections()
	}
	return nil
}
func (e *Engine) Resolve(ctx context.Context, uri string) (music.Playlist, error) {
	ctx, release := e.metadataContext(ctx)
	defer release()
	if err := ctx.Err(); err != nil {
		return music.Playlist{}, err
	}
	id, err := librespot.SpotifyIdFromUri(uri)
	if err != nil {
		return music.Playlist{}, errors.New("invalid Spotify URI")
	}
	if id.Type() != librespot.SpotifyIdTypeTrack && id.Type() != librespot.SpotifyIdTypeAlbum && id.Type() != librespot.SpotifyIdTypePlaylist {
		return music.Playlist{}, errors.New("unsupported Spotify context")
	}
	e.mu.RLock()
	s := e.session
	closed := e.closed
	e.mu.RUnlock()
	if closed {
		return music.Playlist{}, errors.New("engine closed")
	}
	if s == nil {
		return music.Playlist{}, errNotConnected
	}
	sp := s.Spclient()
	var rawErr error
	var resolved *spclient.ContextResolver
	if id.Type() == librespot.SpotifyIdTypeTrack { // Resolve bare tracks through their metadata; context endpoints may supply no pages.
		tracks, err := e.fetchTracks(ctx, sp, []string{uri})
		if err != nil {
			return music.Playlist{}, err
		}
		return music.Playlist{ID: uri, Name: tracks[0].Title, Tracks: tracks, FetchedAt: time.Now()}, nil
	}
	if id.Type() == librespot.SpotifyIdTypePlaylist {
		contextData, err := sp.PlaylistContext(ctx, *id)
		if err != nil {
			return music.Playlist{}, err
		}
		resolved, rawErr = spclient.NewContextResolver(ctx, &librespot.NullLogger{}, sp, contextData)
	} else {
		contextData, err := sp.ContextResolve(ctx, uri)
		if err != nil {
			return music.Playlist{}, err
		}
		resolved, rawErr = spclient.NewContextResolver(ctx, &librespot.NullLogger{}, sp, contextData)
	}
	if rawErr != nil {
		return music.Playlist{}, rawErr
	}
	meta := resolved.Metadata()
	pl := music.Playlist{ID: uri, Name: meta["context_description"], Description: meta["context_long_description"], Version: meta["playlist.revision"], FetchedAt: time.Now()}
	var uris []string
	var ordered []music.Track
	const maxPages = 40
	const maxTracks = 1000
	for page := 0; page <= maxPages; page++ {
		items, err := resolved.Page(ctx, page)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return music.Playlist{}, err
		}
		if page == maxPages {
			return music.Playlist{}, errors.New("context exceeds 40-page limit")
		}
		for _, item := range items {
			itemURI := item.GetUri()
			if itemURI == "" && len(item.GetGid()) == 16 {
				itemURI = librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeTrack, item.GetGid()).Uri()
			}
			if _, err := trackID(itemURI); err != nil {
				if itemURI == "" {
					itemURI = fmt.Sprintf("unavailable:%d", len(ordered))
				}
				entry := PlaylistEntry(itemURI, item.GetMetadata())
				entry.Title = "Unavailable or unsupported playlist item"
				ordered = append(ordered, entry)
			} else {
				uris = append(uris, itemURI)
				ordered = append(ordered, PlaylistEntry(itemURI, item.GetMetadata()))
			}
			if len(ordered) > maxTracks {
				return music.Playlist{}, errors.New("context exceeds 1000-track limit")
			}
		}
	}
	if id.Type() == librespot.SpotifyIdTypePlaylist {
		latest, err := sp.PlaylistContext(ctx, *id)
		if err != nil {
			return music.Playlist{}, err
		}
		if err := ValidatePlaylistRevision(pl.Version, latest.GetMetadata()["playlist.revision"]); err != nil {
			return music.Playlist{}, err
		}
	}
	tracks, err := e.fetchTracks(ctx, sp, uris)
	if err != nil {
		return music.Playlist{}, err
	}
	metadataByURI := make(map[string]music.Track, len(tracks))
	for _, track := range tracks {
		metadataByURI[track.URI] = track
	}
	for i, entry := range ordered {
		if track, ok := metadataByURI[entry.URI]; ok {
			track.AddedAt = entry.AddedAt
			ordered[i] = track
		}
	}
	pl.Tracks = ordered
	if pl.Name == "" {
		pl.Name = uri
	}
	return pl, nil
}

// TrackFromMetadata converts native provider track data into the player track representation.
func TrackFromMetadata(uri string, m *metadata.Track) music.Track {
	album := m.GetAlbum()
	t := music.Track{URI: uri, Title: m.GetName(), Album: album.GetName(), Label: album.GetLabel(), Released: metadataRelease(album.GetDate()), DurationMS: int64(m.GetDuration())}
	// The display name is not an identity; only the metadata GID is canonical.
	var albumURI string
	if len(album.GetGid()) == 16 {
		albumURI = librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeAlbum, album.GetGid()).Uri()
	}
	t.AlbumURI = albumURI
	artists := make([]string, 0, len(m.GetArtist()))
	seenArtists := make(map[string]bool)
	for _, a := range m.GetArtist() {
		artists = append(artists, a.GetName())
		if a == nil || len(a.GetGid()) != 16 || a.GetName() == "" {
			continue
		}
		artistURI := librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeArtist, a.GetGid()).Uri()
		if !seenArtists[artistURI] {
			seenArtists[artistURI] = true
			t.Artists = append(t.Artists, music.Artist{URI: artistURI, Name: a.GetName()})
		}
	}
	t.Artist = strings.Join(artists, ", ")
	t.ImageURL = bestCoverURL(m.GetAlbum().GetCoverGroup().GetImage())
	return t
}

// ForceAuthorization requests a fresh grant on the next explicit Connect.
// Existing encrypted credentials are replaced only after the new grant succeeds.
func (e *Engine) ForceAuthorization() { e.mu.Lock(); defer e.mu.Unlock(); e.forceAuth = true }
