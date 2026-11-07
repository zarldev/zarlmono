// Package ui provides the standalone terminal player.
package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zkit/tui/appearance"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

const (
	pageSavedSearch           = "Saved Search"
	pageQueue                 = "Queue"
	pageHelp                  = "Help"
	overlayAuth               = "auth"
	keyBackspace              = "backspace"
	hintEscCancel             = "Esc cancel"
	lyricsLoadingFallback     = "LRCLIB enabled; loading lyrics…"
	overlayHelp               = "help"
	overlayError              = "error"
	overlayLibraryAuthConfirm = "libraryauth-confirm"
	overlayLibraryAuthWait    = "libraryauth-wait"
	keyEsc                    = "esc"
	loadingLyrics             = "loading lyrics…"
	loadLibraryKind           = "library"
	pollLibraryKind           = "librarypoll"
	overlayMenu               = "menu"
	overlayLyricsConsent      = "lyrics-consent"
	openKind                  = "open"
	overlayPass               = "pass"
	lyricsAdvanceAction       = "lyrics-advance"
	lyricsDelayAction         = "lyrics-delay"
	lyricsResetAction         = "lyrics-reset"
	nowPlayingLabel           = "now playing"
)

type Options struct {
	Demo                bool
	DataDir             string
	Theme               string
	Workspace           string
	ASCII               bool
	AutoUnlock          bool
	ArtworkCacheMiB     int // 0 uses 1024 MiB; otherwise 16..8192
	ArtworkCacheEntries int // 0 uses 8192; otherwise 1..65536
}

func artworkKey(url string) string { return strings.TrimSpace(url) }

type model struct {
	ctx                      context.Context
	catalog                  catalogSearchState
	catalogCancel            context.CancelFunc
	catalogRequest           uint64
	service                  music.Service
	options                  Options
	program                  *tea.Program
	width, height            int
	resizeGen                uint64
	page                     string
	overlay                  string
	interactionReturnOverlay string
	menu                     menuState
	history                  []*pageLocation
	historyAlbumCursor       *albumPaneState
	historyAccount           string
	interactionScroll        int
	interactionKind          string
	input                    string
	phase                    int
	passphrase               string
	library                  []music.Playlist
	tracks                   []music.Track
	results                  []music.Track
	selected                 int
	artistChoices            []music.Artist
	artistChoiceIndex        int
	artistChoiceRequest      uint64
	playlist                 string
	searchQuery              string
	playlistID               string
	currentContext           bool
	viewGen                  uint64
	pendingNavigationGen     uint64 // only explicit open/search, not refreshes
	navigationEpoch          uint64 // user keypresses supersede the startup selection
	pollPending              bool   // explicit F5 refresh only
	lastPoll                 time.Time
	updates                  *retrievalUpdates
	watch                    refreshIntent
	authCancel               context.CancelFunc
	authGen                  uint64
	playback                 music.Playback
	status                   string
	requestStatus            music.RequestStatus
	busy                     bool
	auth                     music.AuthCode
	palette                  theme.Theme
	appearanceStore          *appearance.Store
	appearanceChoice         appearance.Choice
	appearanceChecked        time.Time
	themePicker              *appearance.Picker
	themeBefore              theme.Theme
	themeStatusBefore        string
	image                    artwork
	imageURL                 string
	headerArt                *previewLoader
	headerGen                uint64
	headerQueuedURL          string
	output                   *imageOutput
	libraryStatus            string
	restoreResult            <-chan restored
	playingName              string
	collections              music.Collections
	homeSort                 [2]browseSort
	artistSort               browseSort
	homeColumn               int
	homeQuery                string
	searchHome               bool
	artistID                 string
	artistName               string
	artistDiscography        []music.SavedItem
	artistDiscographyState   string
	artistViewGen            uint64
	artistCatalogLoaded      bool
	artistPollPending        bool
	artistRefreshPending     bool
	artistLastPoll           time.Time
	artistPaging             bool
	artistPageComplete       bool
	artistNextOffset         int
	artistPagePending        bool
	artistPageError          bool
	artistNavCount           uint64
	artistPageNavBaseline    uint64
	artistLocalPages         int
	artistLocalMiss          bool
	commandError             string
	refreshError             string
	detailTitle              string
	detailError              string
	libraryAuth              *libraryAuthFlow
	libraryAuthURL           string
	libraryAuthErr           error
	splash                   bool
	logs                     logViewState
	preview                  previewState
	lyrics                   lyricsState
	lyricsOffsetWriter       *lyricsOffsetStore
	albumPane                albumPaneState
}

// updateHeaderArtwork uses only in-memory lookups and the owned worker; no Tea command performs image IO.
func (m *model) updateHeaderArtwork(_ time.Time) {
	url := artworkKey(m.playback.Track.ImageURL)
	if m.options.Demo {
		url = "demo"
	}
	if url != m.imageURL {
		m.imageURL = url
		m.image = artwork{}
		m.headerGen++
		m.headerQueuedURL = ""
		if m.headerArt != nil {
			m.headerArt.cancelActive()
		}
	}
	if m.headerArt != nil {
		for {
			select {
			case result := <-m.headerArt.results:
				if result.gen == m.headerGen && result.url == url && url != "" {
					m.image = result.art
				}
			default:
				goto drainedHeader
			}
		}
	}
drainedHeader:
	if url != "" && m.headerArt != nil && m.headerQueuedURL != url {
		m.headerArt.submit(previewRequest{url: url, gen: m.headerGen})
		m.headerQueuedURL = url
	}
}

type loaded struct {
	kind           string
	gen            uint64
	id             string
	library        []music.Playlist
	playlist       music.Playlist
	tracks         []music.Track
	collections    music.Collections
	requestStatus  music.RequestStatus
	hasCollections bool
	collectionsErr error
	err            error
	updated        <-chan struct{}
	origin         *pageLocation
	query          string
}

type done struct {
	err         error
	connect     bool
	gen         uint64
	started     bool
	contextName string
	action      music.Action
}
type authMessage struct {
	code music.AuthCode
	gen  uint64
}
type tick struct{}
type artResizeSettled struct{ gen uint64 }
type splashDone struct{}
type restored struct{ err error }

// NewModel constructs the player without starting IO; useful for embedding and tests.
func NewModel(ctx context.Context, service music.Service, options Options) tea.Model {
	return newModel(ctx, service, options)
}

func newModel(ctx context.Context, service music.Service, options Options) *model {
	if ctx == nil {
		ctx = context.Background()
	}
	palette, ok := resolvePlayerTheme(options.Theme)
	if !ok {
		palette = playerTheme()
	}
	if options.Workspace == "" {
		options.Workspace = currentWorkspace()
	}
	store, choice, diagnostic := resolveAppearance(ctx, options)
	if options.Theme == "" && choice.Name != "" {
		palette = choice.Theme
	}
	// resolveAppearance just read this choice; the first refresh is due after
	// the normal interval, not again on the first event-loop tick.
	return &model{ctx: ctx, service: service, options: options, page: pageLibrary, palette: palette, width: 80, height: 24, appearanceStore: store, appearanceChoice: choice, appearanceChecked: time.Now(), status: diagnostic}
}

// Run owns the event loop and cancels all UI commands before returning.
func Run(ctx context.Context, service music.Service, options Options) error {
	if service == nil {
		return errors.New("player service is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	session, err := NewSession(ctx, service, options)
	if err != nil {
		return err
	}
	defer session.Close()
	m := session.model
	owned := m.ctx
	opts := []tea.ProgramOption{tea.WithContext(owned)}
	if strings.Contains(strings.ToLower(os.Getenv("TERM")), "kitty") || strings.Contains(strings.ToLower(os.Getenv("TERM_PROGRAM")), "ghostty") {
		output := &terminalOutput{File: os.Stdout, graphics: session.AttachGraphics(os.Stdout)}
		opts = append(opts, tea.WithOutput(output))
	}
	p := tea.NewProgram(session, opts...)
	m.program = p
	_, err = p.Run()
	return err
}
func (m *model) Init() tea.Cmd {
	var restore tea.Cmd
	if result := m.restoreResult; result != nil {
		restore = func() tea.Msg {
			select {
			case value := <-result:
				return value
			case <-m.ctx.Done():
				return restored{err: m.ctx.Err()}
			}
		}
	}
	return tea.Batch(m.loadLibrary(), m.loadLastSelection(m.viewGen, m.navigationEpoch, m.service.Snapshot().Account), m.nextTick(), restore, tea.Tick(700*time.Millisecond, func(time.Time) tea.Msg { return splashDone{} }))
}
func (m *model) nextTick() tea.Cmd {
	return tea.Tick(time.Second/30, func(time.Time) tea.Msg { return tick{} })
}
func (m *model) loadLibrary() tea.Cmd {
	return m.libraryCommand(loadLibraryKind, m.viewGen)
}
func (m *model) open(uri string, refresh bool, kind string, gen uint64, origins ...*pageLocation) tea.Cmd {
	var origin *pageLocation
	if len(origins) != 0 {
		origin = origins[0]
	}
	if kind == openKind {
		m.pendingNavigationGen = gen
	}
	return func() tea.Msg {
		entityKind := music.PLAYLIST
		if strings.HasPrefix(uri, "spotify:album:") {
			entityKind = music.ALBUM
		}
		policy := music.PreferLocal
		if refresh {
			policy = music.Revalidate
		}
		r, err := m.service.Get(m.ctx, entityKind, uri, music.Query{Policy: policy, Parts: music.Metadata | music.Tracks})
		p := music.Playlist{}
		if err == nil {
			switch v := r.Value.(type) {
			case music.PlaylistDetails:
				p = v.Playlist
			case music.Album:
				p, _, err = albumViewSnapshot(r)
			default:
				err = music.ErrUnsupported
			}
		}
		v := loaded{kind: kind, gen: gen, id: uri, playlist: p, err: err, updated: r.Updated, origin: origin}
		if r.State.RefreshProblem != nil {
			v.requestStatus = requestStatusFromProblem(r.State.RefreshProblem, "playlist refresh")
		}
		return v
	}
}
func (m *model) search(q string, gen uint64, origins ...*pageLocation) tea.Cmd {
	var origin *pageLocation
	if len(origins) != 0 {
		origin = origins[0]
	}
	m.pendingNavigationGen = gen
	return func() tea.Msg {
		r, err := m.service.Get(m.ctx, music.COLLECTION, searchName, music.Query{Search: q, Policy: music.LocalOnly, Parts: music.Metadata})
		if err != nil {
			return loaded{kind: searchName, gen: gen, err: err, origin: origin, query: q}
		}
		v, ok := r.Value.(music.CollectionDetails)
		if !ok {
			return loaded{kind: searchName, gen: gen, err: music.ErrUnsupported, origin: origin, query: q}
		}
		return loaded{kind: searchName, gen: gen, tracks: v.Tracks, origin: origin, query: q}
	}
}
func (m *model) action(a music.Action) tea.Cmd {
	return func() tea.Msg { return done{err: m.service.Action(m.ctx, a), action: a} }
}
func (m *model) play(tracks []music.Track, index int) tea.Cmd {
	name := nowPlayingLabel
	if m.page == pageTracks && m.playlist != "" {
		name = m.playlist
	} else if m.page == pageArtist && m.albumPane.focused {
		name = m.albumPane.playlist.Name
		if name == "" {
			rows := m.artistAlbums()
			if m.selected >= 0 && m.selected < len(rows) {
				name = rows[m.selected].Name
			}
		}
		if name == "" {
			name = nowPlayingLabel
		}
	}
	return func() tea.Msg {
		if index < 0 || index >= len(tracks) {
			return done{err: music.ErrInvalidRef, started: true, contextName: name}
		}
		refs := make([]music.Ref, len(tracks))
		for i, t := range tracks {
			refs[i] = music.Ref{Kind: music.TRACK, ID: t.URI}
		}
		_, err := m.service.PlayEntity(m.ctx, music.TRACK, tracks[index].URI, music.PlayOptions{Context: refs, Index: index})
		return done{err: err, started: true, contextName: name}
	}
}
func (m *model) connect(pass string, ctx context.Context, gen uint64) tea.Cmd {
	return func() tea.Msg {
		e := m.service.Connect(ctx, pass, func(c music.AuthCode) {
			if m.program != nil {
				m.program.Send(authMessage{c, gen})
			}
		})
		return done{err: e, connect: true, gen: gen}
	}
}
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.checkHistoryAccount()
	if m.interactionKind != m.overlay {
		m.resetInteractionScroll()
	}
	switch v := msg.(type) {
	case lyricsConsentResult:
		m.receiveLyricsConsent(v)
	case logsResult:
		m.receiveLogs(v)
	case lyricsConsentLookup:
		m.receiveLyricsConsentLookup(v)
	case splashDone:
		m.splash = false
	case restored:
		m.playback = m.readPlayback()
		if v.err == nil && m.playback.Ready {
			m.status = "session unlocked"
			return m, m.loadLibrary()
		}
		if v.err != nil {
			m.status = m.safeSessionStatus()
		}
	case tea.WindowSizeMsg:
		if m.width == v.Width && m.height == v.Height {
			break
		}
		m.width, m.height = v.Width, v.Height
		m.clampLyricsScroll()
		if m.page == pageArtist && m.albumPane.focused && len(m.albumSongs()) == 0 {
			m.albumPane.focused = false
		}
		m.resizeGen++
		if m.output != nil {
			m.output.invalidate()
			gen := m.resizeGen
			return m, tea.Batch(tea.Raw("\x1b7\x1b8"), tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg {
				return artResizeSettled{gen: gen}
			}))
		}
	case artResizeSettled:
		if v.gen == m.resizeGen && m.output != nil {
			m.output.invalidate()
			return m, tea.Raw("\x1b7\x1b8")
		}
	default:
		return m.updatePeriodic(msg)
	}
	return m, nil
}

func (m *model) updatePeriodic(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tick:
		m.pollLyricsOffsetWrites()
		appearancePoll := m.appearanceRefresh()
		var poll tea.Cmd
		m.syncRetrievalView()
		if !m.logs.active {
			poll = m.drainRetrievalUpdate()
		}
		if m.logs.active {
			m.playback = m.readPlayback()
			return m, tea.Batch(m.nextTick(), appearancePoll, m.pollLogs(time.Now()))
		}
		m.playback = m.readPlayback()
		m.checkHistoryAccount()
		m.previewTick(time.Now())
		m.lyricsTick(time.Now())
		var libraryLoad tea.Cmd
		if flow := m.libraryAuth; flow != nil {
			select {
			case raw := <-flow.url:
				if m.overlay == overlayLibraryAuthWait {
					m.libraryAuthURL = raw
				}
			default:
			}
			select {
			case <-flow.done:
				result := <-flow.result
				m.libraryAuth = nil
				m.libraryAuthURL = ""
				m.libraryAuthErr = result.err
				if m.overlay == overlayLibraryAuthWait {
					m.closeOverlay()
					switch {
					case result.err == nil:
						if m.page == pageArtist {
							m.status = "library authorized; loading artist albums…"
							libraryLoad = m.loadArtistAlbums()
						} else {
							m.status = "library authorized; loading saved library…"
							libraryLoad = m.loadLibrary()
						}
					case errors.Is(result.err, context.Canceled):
						m.status = "library authorization canceled"
					default:
						switch {
						case errors.Is(result.err, music.ErrLibraryAuthorizationDenied):
							m.status = "Spotify authorization was denied; playback is unchanged"
						case errors.Is(result.err, music.ErrLibraryAuthorizationRequired):
							m.status = "saved library authorization required; use m → Authorize saved library"
						case errors.Is(result.err, music.ErrLibraryAccountMismatch):
							m.status = "Spotify account mismatch; playback is unchanged"
						case errors.Is(result.err, music.ErrLibraryKeyringUnavailable):
							m.status = "saved library keyring unavailable"
						case errors.Is(result.err, music.ErrLibraryAuthorizationConfig):
							m.status = "saved library authorization configuration invalid"
						default:
							m.status = "library authorization failed (check callback or network)"
						}
					}
				}
			default:
			}
		}
		if m.page == pageArtist {
			poll = tea.Batch(poll, m.nextArtistPage())
		}
		if m.page == catalogSearchPage {
			poll = tea.Batch(poll, m.nextCatalogPage())
		}
		m.lyricsTick(time.Now())
		if m.playback.Error != "" {
			m.status = m.playback.Error
		}
		m.updateHeaderArtwork(time.Now())
		if m.output != nil {
			return m, tea.Batch(m.nextTick(), appearancePoll, poll, libraryLoad, tea.Raw("\x1b7\x1b8"))
		}
		return m, tea.Batch(m.nextTick(), appearancePoll, poll, libraryLoad)
	case appearanceResolved:
		m.receiveAppearance(v)
	case artwork:
		v.url = artworkKey(v.url)
		if v.url == m.imageURL {
			m.image = v
			if m.output != nil {
				return m, tea.Raw("\x1b7\x1b8")
			}
		}
	case authMessage:
		if v.gen != m.authGen || m.overlay != overlayAuth {
			break
		}
		m.auth = v.code
		m.status = "Authorize using the URL and code below"
	case done:
		if v.connect && v.gen != m.authGen {
			break
		}
		if v.connect {
			m.cancelAuth()
		}
		m.busy = false
		if v.err != nil {
			if v.connect {
				if m.passwordlessSession() {
					m.status = m.safeSessionStatus()
				} else {
					m.status = "connection failed (check vault passphrase or network)"
				}
			} else {
				m.status = v.err.Error()
			}
		} else {
			m.status = "done"
			if v.action.Kind == "enqueue" {
				m.status = enqueueStatus(v.action.Track)
			}
			if v.started {
				m.playingName = v.contextName
			}
			if v.connect {
				m.closeOverlay()
				m.auth = music.AuthCode{}
				if service, ok := m.service.(interface{ SessionStatus() string }); ok {
					m.status = service.SessionStatus()
				}
			}
		}
		m.commandError = ""
		if v.err != nil {
			m.commandError = m.status
		}
		m.playback = m.readPlayback()
	case lastSelectionResult:
		m.receiveLastSelection(v)
	default:
		return m.updateNavigation(msg)
	}
	return m, nil
}

func (m *model) updateNavigation(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case catalogSearchResult:
		m.receiveCatalog(v)
		return m, nil
	case loaded:
		if (v.kind == openKind || v.kind == searchName) && m.pendingNavigationGen == v.gen {
			m.pendingNavigationGen = 0
		}
		if v.origin != nil && v.origin.account != m.playback.Account {
			if v.gen == m.viewGen {
				m.busy = false
			}
			break // An old account's navigation result cannot publish into this one.
		}
		if v.kind == pollRequestKind || v.kind == pollLibraryKind {
			m.pollPending = false
		}
		if v.kind != loadLibraryKind && v.gen != m.viewGen {
			break
		}
		selectedHomeID := ""
		if v.kind == loadLibraryKind || v.kind == pollLibraryKind {
			selectedHomeID = m.selectedHomeID()
			if v.hasCollections {
				if v.collectionsErr == nil {
					m.collections = v.collections
				} else {
					m.collections.ArtistState, m.collections.AlbumState = "saved artists unavailable", "saved albums unavailable"
				}
				m.keepHomeID(selectedHomeID)
			}
		}
		if v.kind == loadLibraryKind || v.kind == pollLibraryKind {
			if v.gen == m.viewGen {
				m.watchRetrieval(refreshIntent{kind: loadLibraryKind, gen: v.gen}, v.updated)
			}
		}
		if v.kind == loadLibraryKind || v.kind == pollLibraryKind {
			if m.page == pageLibrary || m.requestStatus.HTTPStatus == 0 {
				if v.requestStatus.HTTPStatus != 0 || m.page == pageLibrary {
					m.requestStatus = v.requestStatus
				}
			}
		}
		if v.kind != pollRequestKind {
			m.busy = false
		}
		if v.err != nil {
			if v.kind == openKind || v.kind == searchName {
				m.commandError = v.err.Error()
			}
			if v.kind == loadLibraryKind || v.kind == pollLibraryKind {
				m.libraryStatus = v.err.Error()
			}
			if v.kind != pollRequestKind {
				m.status = v.err.Error()
			}
			break
		}
		if v.kind == openKind || v.kind == searchName {
			m.commandError = ""
		}
		switch v.kind {
		case loadLibraryKind, pollLibraryKind:
			m.library = v.library
			m.keepHomeID(selectedHomeID)
			m.libraryStatus = fmt.Sprintf("%d saved playlists", len(v.library))
			if len(v.library) == 0 {
				m.libraryStatus = "no saved playlists returned"
			}
			m.status = m.libraryStatus
			if m.page == pageLibrary {
				m.clamp()
			}
		case openKind, pollRequestKind:
			if v.kind == pollRequestKind && (m.page != pageTracks || m.playlistID != v.id) {
				break
			}
			if v.kind == openKind {
				m.rememberPage(pageTracks, v.id, v.origin)
			}
			previous, occurrence, index := "", 0, m.selected
			if v.kind == pollRequestKind && index >= 0 && index < len(m.tracks) {
				previous = m.tracks[index].URI
				for _, t := range m.tracks[:index] {
					if t.URI == previous {
						occurrence++
					}
				}
			}
			m.tracks = browsableTracks(v.playlist.Tracks)
			m.playlistID = v.id
			m.playlist = playlistHeading(v.id, v.playlist)
			m.currentContext = false
			m.page = pageTracks
			m.restorePolledSelection(v.kind, index, previous, occurrence)
			m.status = v.playlist.Status
			m.refreshError = v.playlist.RefreshError
			if m.refreshError == "" && strings.HasPrefix(v.playlist.Status, "refresh error") {
				m.refreshError = "failed; cached tracks retained"
			}
			m.requestStatus = v.requestStatus
			m.watchRetrieval(refreshIntent{kind: pollRequestKind, id: v.id, gen: m.viewGen}, v.updated)
			if v.kind == openKind {
				return m, m.loadLibrary()
			}
		case searchName:
			m.rememberPage(pageSavedSearch, v.query, v.origin)
			m.searchQuery = v.query
			m.results = browsableTracks(v.tracks)
			m.page = pageSavedSearch
			m.selected = 0
			m.status = fmt.Sprintf("%d cached tracks", len(m.results))
		}
	default:
		return m.updateSelection(msg)
	}
	return m, nil
}

func (m *model) restorePolledSelection(kind string, index int, previous string, occurrence int) {
	if kind == openKind {
		m.selected = 0
		return
	}
	m.selected = index
	for i, track := range m.tracks {
		if track.URI == previous && previous != "" {
			if occurrence == 0 {
				m.selected = i
				break
			}
			occurrence--
		}
	}
	m.clamp()
}

func (m *model) updateSelection(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case artistChoiceResult:
		return m, m.receiveArtistChoices(v)
	case discographyLoaded:
		if v.poll {
			m.artistPollPending = false
		}
		return m, m.receiveDiscography(v)
	case tea.MouseWheelMsg:
		m.wheelLyrics(v) // Other panes do not own wheel scrolling.
		return m, nil
	default:
		return m.updateKey(msg)
	}
}

func (m *model) updateKey(msg tea.Msg) (tea.Model, tea.Cmd) {
	v, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	key := v.String()
	m.navigationEpoch++
	m.historyAlbumCursor = nil // A new key supersedes delayed cursor restoration.
	m.splash = false
	if key == "ctrl+c" || key == "ctrl+q" {
		m.cancelAuth()
		return m, tea.Quit
	}
	// Never feed this control chord to text editors or authorization panels.
	if key == "ctrl+t" {
		if m.overlay == "" && !m.logs.active {
			m.startThemePicker()
		}
		return m, nil
	}
	if m.overlay == themeOverlayName {
		m.themeKey(key)
		return m, nil
	}
	if m.logs.active {
		if key == "d" || key == keyEsc || key == keyBackspace {
			return m, m.toggleLogs()
		}
		m.logsKey(key)
		return m, nil
	}
	if m.interactionKind != m.overlay {
		m.resetInteractionScroll()
	}
	if m.overlay != "" {
		return m, m.handleOverlay(v)
	}
	if cmd, handled := m.handleMediaKey(key); handled {
		return m, cmd
	}
	if cmd, handled := m.handleViewKey(key); handled {
		return m, cmd
	}
	switch key {
	case "v":
		m.togglePreview(time.Now())
		if m.page == pageArtist && m.albumPane.focused && len(m.albumSongs()) == 0 {
			m.albumPane.focused = false
		}
	case "t":
		m.cycleBrowseSort()
	case keyEsc, "delete":
		if m.page == pageArtist && m.albumPane.focused && len(m.albumSongs()) > 0 {
			m.albumPane.focused = false
			break
		}
		if cmd, ok := m.previousPage(); ok {
			return m, cmd
		}
		if m.page != pageLibrary {
			m.viewGen++
			m.page = pageLibrary
			m.selected = 0
			m.albumPane = albumPaneState{}
		}
		if m.page == pageLibrary {
			m.homeQuery = ""
			m.selected = 0
		}
	case keyBackspace:
		cmd, _ := m.previousPage()
		return m, cmd
	case tabKey, "right":
		switch m.page {
		case pageLibrary:
			m.moveHomeColumn(1)
		case pageArtist:
			m.albumPaneTick(time.Now())
			if key == tabKey && m.albumPane.focused {
				m.albumPane.focused = false
			} else if len(m.albumSongs()) > 0 {
				m.albumPane.focused = true
			}
		case catalogSearchPage:
			m.catalog.column = (m.catalog.column + 1) % 3
			m.selected = 0
		}
	case "shift+tab", "left":
		switch m.page {
		case pageLibrary:
			m.moveHomeColumn(-1)
		case pageArtist:
			m.albumPaneTick(time.Now())
			if m.albumPane.focused {
				m.albumPane.focused = false
			} else if key == "shift+tab" && len(m.albumSongs()) > 0 {
				m.albumPane.focused = true
			}
		case catalogSearchPage:
			m.catalog.column = (m.catalog.column + 2) % 3
			m.selected = 0
		}
	case "j", artistPickerDown:
		if m.page == pageArtist {
			m.albumPaneTick(time.Now())
			if m.albumPane.focused {
				if tracks := m.albumSongs(); len(tracks) > 0 {
					m.albumPane.song = min(m.albumPane.song+1, len(tracks)-1)
				}
				break
			}
			m.artistNavCount++
		}
		m.selected++
		m.clamp()
		if m.page == catalogSearchPage {
			m.catalog.pagingError = false
			m.catalog.pageArmed = true
			return m, m.nextCatalogPage()
		}
	case "k", "up":
		if m.page == pageArtist {
			m.albumPaneTick(time.Now())
			if m.albumPane.focused {
				m.albumPane.song = max(0, m.albumPane.song-1)
				break
			}
			m.artistNavCount++
		}
		m.selected--
		m.clamp()
	case artistPickerEnter:
		return m, m.activate()
	case "a":
		return m, m.jumpArtist()
	case "e":
		t, ok := m.currentTrack()
		if !ok {
			m.status = "select a track to enqueue"
			break
		}
		return m, m.action(music.Action{Kind: "enqueue", Track: t})
	}
	return m, nil
}

func (m *model) playlistURI() string { return m.playlistID }
func (m *model) passwordlessSession() bool {
	service, ok := m.service.(interface{ PasswordlessSession() bool })
	return ok && service.PasswordlessSession()
}

func (m *model) safeSessionStatus() string {
	if service, ok := m.service.(interface{ SessionStatus() string }); ok {
		if status := service.SessionStatus(); status != "" {
			return status
		}
	}
	return "automatic playback restore unavailable; unlock desktop keyring or connect once"
}

func (m *model) cancelAuth() {
	if m.authCancel != nil {
		m.authCancel()
		m.authCancel = nil
	}
	m.authGen++
	m.auth = music.AuthCode{}
	m.passphrase = ""
}
func (m *model) currentTrack() (music.Track, bool) {
	if m.page == pageArtist && m.albumPane.focused {
		tracks := m.albumSongs()
		if m.albumPane.song >= 0 && m.albumPane.song < len(tracks) {
			return tracks[m.albumPane.song], true
		}
		return music.Track{}, false
	}
	var ts []music.Track
	switch m.page {
	case catalogSearchPage:
		if m.catalog.column == 2 && m.catalog.account == m.playback.Account {
			ts = m.catalog.page.Tracks
		}
	case pageTracks:
		ts = m.tracks
	case pageSavedSearch:
		ts = m.results
	case pageQueue:
		ts = m.playback.Queue
	}
	if m.selected >= 0 && m.selected < len(ts) {
		return ts[m.selected], true
	}
	return music.Track{}, false
}
func (m *model) count() int {
	switch m.page {
	case catalogSearchPage:
		if m.catalog.account == m.playback.Account {
			return m.catalogCount()
		}
		return 0
	case pageLibrary:
		return len(m.homeRows(m.homeColumn))
	case pageArtist:
		return len(m.artistAlbums())
	case pageTracks:
		return len(m.tracks)
	case pageSavedSearch:
		return len(m.results)
	case pageHelp:
		return len(helpEntries())
	case pageQueue:
		return len(m.playback.Queue)
	}
	return 0
}
func (m *model) clamp() { m.selected = max(0, min(m.selected, m.count()-1)) }
func (m *model) activate() tea.Cmd {
	if m.page == catalogSearchPage {
		return m.activateCatalog()
	}
	if m.page == pageLibrary {
		rows := m.homeRows(m.homeColumn)
		if m.selected < 0 || m.selected >= len(rows) {
			if m.homeColumn > 0 {
				m.openSavedError()
			}
			return nil
		}
		item := rows[m.selected]
		if m.homeColumn == 1 {
			m.rememberPage(pageArtist, item.ID, m.capturePage())
			m.viewGen++
			m.page, m.artistID, m.artistName, m.selected = pageArtist, item.ID, item.Name, 0
			m.albumPane = albumPaneState{}
			return m.loadArtistAlbums()
		}
		origin := m.capturePage()
		m.busy = true
		m.viewGen++
		return m.open(item.ID, false, openKind, m.viewGen, origin)
	}
	if m.page == pageArtist {
		rows := m.artistAlbums()
		if m.albumPane.focused {
			tracks := m.albumSongs()
			if m.albumPane.song < 0 || m.albumPane.song >= len(tracks) {
				return nil
			}
			return m.play(tracks, m.albumPane.song)
		}
		if m.selected >= 0 && m.selected < len(rows) {
			m.busy = true
			origin := m.capturePage()
			m.viewGen++
			return m.open(rows[m.selected].ID, false, openKind, m.viewGen, origin)
		}
		return nil
	}
	if t, ok := m.currentTrack(); ok {
		if m.page == pageTracks {
			return m.play(append([]music.Track(nil), m.tracks...), m.selected)
		}
		return m.play([]music.Track{t}, 0)
	}
	return nil
}
func (m *model) handleOverlay(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if m.overlay == overlayMenu {
		return m.handleMenuKey(key)
	}
	if m.overlay == overlayArt {
		if key == keyEsc || key == keyBackspace {
			m.closeOverlay()
			return nil
		}
		if cmd, handled := m.handleMediaKey(key); handled {
			return cmd
		}
		if cmd, handled := m.handleViewKey(key); handled {
			return cmd
		}
		return nil
	}
	if m.overlay == overlayArtistPicker {
		if key == keyEsc || key == keyBackspace {
			m.closeOverlay()
			m.artistChoices = nil
			return nil
		}
		return m.handleArtistPicker(key)
	}
	if m.overlay == overlayLyricsConsent {
		switch key {
		case artistPickerEnter:
			return m.setLyricsFallback(!m.lyrics.consent.allowed)
		case keyEsc, keyBackspace:
			m.closeOverlay()
		}
		return nil
	}
	if m.interactionVisible() && m.overlay != searchName && m.overlay != overlayCatalogSearch && m.overlay != openKind && m.overlay != overlayPass {
		switch key {
		case pageUpKey:
			m.scrollInteraction(-max(1, m.interactionRows()-3))
			return nil
		case pageDownKey:
			m.scrollInteraction(max(1, m.interactionRows()-3))
			return nil
		case "j", artistPickerDown:
			m.scrollInteraction(1)
			return nil
		case "k", "up":
			m.scrollInteraction(-1)
			return nil
		}
	}
	if key == keyEsc || key == keyBackspace && m.overlay != searchName && m.overlay != overlayCatalogSearch && m.overlay != openKind && m.overlay != overlayPass {
		if m.overlay == overlayAuth {
			m.cancelAuth()
			m.busy = false
		}
		if m.overlay == overlayLibraryAuthWait {
			if m.libraryAuth != nil {
				m.libraryAuth.cancel()
			}
			m.libraryAuthURL = ""
			m.status = "library authorization canceled"
		}
		m.closeOverlay()
		m.input = ""
		m.phase = 0
		m.passphrase = ""
		return nil
	}
	if m.overlay == overlayLibraryAuthConfirm {
		if key == artistPickerEnter {
			if m.libraryAuth != nil {
				m.status = "previous library authorization still closing; please wait"
				return nil
			}
			if m.options.Demo {
				m.status = "saved library authorization unavailable in demo mode"
				return nil
			}
			if !m.readPlayback().Ready {
				m.status = "connect playback before authorizing saved library"
				return nil
			}
			if _, ok := m.service.(interface {
				AuthorizeSavedLibrary(context.Context, func(string)) error
			}); !ok {
				m.status = "saved library authorization unavailable for this service"
				return nil
			}
			m.libraryAuthErr = nil
			m.libraryAuthURL = ""
			m.libraryAuth = startLibraryAuth(m.ctx, m.service)
			m.overlay = overlayLibraryAuthWait
			m.resetInteractionScroll()
		}
		return nil
	}
	if m.overlay == overlayLibraryAuthWait {
		return nil
	}
	if m.overlay == overlayError {
		if key == artistPickerEnter {
			m.closeOverlay()
		}
		return nil
	}
	if m.overlay == overlayHelp {
		if key == artistPickerEnter {
			m.closeOverlay()
		}
		return nil
	}
	return m.handleOverlayInput(k, key)
}

func (m *model) handleOverlayInput(k tea.KeyPressMsg, key string) tea.Cmd {
	var origin *pageLocation
	if key == artistPickerEnter && (m.overlay == searchName || m.overlay == overlayCatalogSearch || m.overlay == openKind) {
		origin = m.capturePage()
		origin.overlay = m.interactionReturnOverlay
		if origin.overlay == overlayMenu {
			origin.overlay = m.menu.origin
		}
	}
	if key == artistPickerEnter {
		value := strings.TrimSpace(m.input)
		if m.overlay == overlayPass {
			value = m.input
		}
		m.input = ""
		switch m.overlay {
		case overlayCatalogSearch:
			m.overlay, m.interactionReturnOverlay = "", ""
			if value == "" {
				return nil
			}
			if _, err := music.ParseCatalogQuery(value, 0); err != nil {
				m.status = err.Error()
				return nil
			}
			m.busy = true
			m.viewGen++
			m.pendingNavigationGen = m.viewGen
			return m.catalogCommand(value, 0, m.viewGen, origin)
		case searchName:
			m.overlay, m.interactionReturnOverlay = "", ""
			if m.searchHome {
				m.homeQuery, m.selected = value, 0
				m.status = ""
				return nil
			}
			if value != "" {
				m.busy = true
				m.viewGen++
				return m.search(value, m.viewGen, origin)
			}
		case openKind:
			if value == "" {
				m.closeOverlay()
				return nil
			}
			m.overlay, m.interactionReturnOverlay = "", ""
			if value != "" {
				m.busy = true
				m.viewGen++
				return m.open(value, false, openKind, m.viewGen, origin)
			}
		case overlayPass:
			if value == "" {
				m.status = "Passphrase cannot be empty"
				return nil
			}
			if m.phase == 0 {
				m.passphrase = value
				m.phase = 1
				return nil
			}
			m.phase = 0
			if value != m.passphrase {
				m.passphrase = ""
				m.status = "Passphrases do not match"
				return nil
			}
			pass := m.passphrase
			m.passphrase = ""
			m.overlay = overlayAuth
			m.resetInteractionScroll()
			m.busy = true
			ctx, cancel := context.WithTimeout(m.ctx, 5*time.Minute)
			m.authCancel = cancel
			m.authGen++
			return m.connect(pass, ctx, m.authGen)
		}
		return nil
	}
	if key == "delete" {
		return nil
	}
	if key == keyBackspace {
		r := []rune(m.input)
		if len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
		return nil
	}
	if k.Key().Text != "" {
		m.input += k.Key().Text
	}
	return nil
}
func (m *model) View() tea.View {
	var v tea.View
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "zarlamp"
	if m.options.Demo {
		v.WindowTitle += " — demo / no audio"
	}
	if m.width < 1 || m.height < 1 {
		return v
	}
	b := uv.NewScreenBuffer(m.width, m.height)
	m.draw(b)
	v.Content = strings.ReplaceAll(b.Render(), "\r\n", "\n")
	if m.output != nil {
		previewFrame, previewPlacement := m.previewCommands()
		m.output.publishImages(m.imageFrame(), m.imagePlacement(), previewFrame, previewPlacement, v.Content)
	}
	return v
}
func (m *model) line(b uv.Screen, x, y, w int, s string, c theme.Color) {
	if w < 1 || y < 0 || y >= m.height || x >= m.width {
		return
	}
	if x < 0 {
		return
	}
	w = min(w, m.width-x)
	uv.NewStyledString(ansi.Truncate(c.On(tableText(s)), w, "")).Draw(b, uv.Rect(x, y, w, 1))
}
func (m *model) draw(b uv.Screen) {
	w, h := m.width, m.height
	if m.splash {
		m.drawSplash(b)
		return
	}
	if h < 4 {
		m.line(b, 0, 0, w, "zarlamp", m.palette.Primary)
		if h > 1 {
			m.drawBottomBar(b)
		}
		return
	}
	if m.logs.active {
		m.drawLogs(b)
		return
	}
	if m.overlay == overlayArt {
		m.drawArt(b)
		return
	}
	if m.hasPlayingTrack() {
		m.drawNowPlaying(b)
		m.drawProgress(b, m.progressY())
	} else {
		m.drawIdleHeader(b)
	}
	contentY := m.browserContentY()
	separatorY := contentY - 1
	if m.page != pageLibrary && separatorY < m.listBottom() {
		m.chromeLine(b, 0, separatorY, w, m.chrome().PaneTitle(strings.ToLower(m.page), w, true))
	}
	if m.page == pageTracks {
		if m.playlist != "" && contentY < m.listBottom() {
			m.centeredLine(b, contentY, m.playlist, m.palette.Fg)
			contentY++
		}
	} else if m.page != pageLibrary && m.page != pageArtist && m.page != pageQueue && m.page != pageSavedSearch && m.page != catalogSearchPage && m.page != pageHelp && contentY < m.listBottom() {
		m.boldLine(b, 0, contentY, w, strings.ToLower(m.page), m.palette.Fg)
		contentY++
	}
	var entries []string
	switch m.page {
	case pageLibrary:
		m.drawHome(b, contentY)
	case catalogSearchPage:
		m.drawCatalogSearch(b, contentY)
	case pageArtist:
		m.drawArtist(b, contentY)
	case pageTracks:
		m.drawTrackTable(b, m.tracks, contentY)
	case pageSavedSearch:
		m.drawTrackTable(b, m.results, contentY)
	case pageQueue:
		m.drawTrackTable(b, m.playback.Queue, contentY)
	case pageHelp:
		entries = helpEntries()
	}
	available := max(0, h-contentY-2)
	start := ViewportStart(len(entries), m.selected, available)
	for i := start; i < len(entries) && i < start+available; i++ {
		mark := "  "
		color := m.palette.Fg
		if i == m.selected && m.page != pageHelp {
			mark = "› "
			color = m.palette.Primary
		}
		m.line(b, 0, contentY+i-start, w, mark+entries[i], color)
	}
	m.drawPreview(b)
	m.drawBottomBar(b)
	if m.overlay == themeOverlayName {
		m.drawThemePicker(b)
	} else if m.overlay != "" {
		m.drawOverlay(b)
	}
}
func clock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	return fmt.Sprintf("%d:%02d", ms/60000, (ms/1000)%60)
}

// DrawSpectrum paints the supplied levels into rect, preserving the last column
// even when the level count is smaller than the display width.
func DrawSpectrum(b uv.Screen, rect uv.Rectangle, levels []float64, palette theme.Theme) {
	x, y, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	if w < 1 || h < 1 || len(levels) == 0 {
		return
	}
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	for col := range w {
		from := col * len(levels) / w
		to := max(from+1, (col+1)*len(levels)/w)
		level := 0.0
		for _, value := range levels[from:min(to, len(levels))] {
			if value > level {
				level = min(1, value)
			}
		}
		units := int(level * float64(h*8))
		for row := range h {
			n := min(8, max(0, units-(h-row-1)*8))
			if n > 0 {
				uv.NewStyledString(spectrumColour(palette, row, h).On(string(blocks[n]))).Draw(b, uv.Rect(x+col, y+row, 1, 1))
			}
		}
	}
}

func (m *model) spectrum(b uv.Screen, x, y, w, h int) {
	DrawSpectrum(b, uv.Rect(x, y, w, h), m.playback.Spectrum, m.palette)
}
func (m *model) artText(b uv.Screen, x, y, w, h int) {
	if w < 1 || h < 1 {
		return
	}
	if m.output != nil && len(m.image.png) > 0 {
		return
	}
	for row := range h {
		m.line(b, x, y+row, w, strings.Repeat("░", w), m.palette.Muted)
	}
}
func (m *model) drawArt(b uv.Screen) {
	h := m.height
	m.drawProgress(b, 0)
	if h > 1 {
		m.chromeLine(b, 0, 1, m.width, m.chrome().Rule("", m.width, false))
	}
	m.drawArtCaption(b)
	x, y, cols, rows := m.artRect()
	m.artText(b, x, y, cols, rows)
	if spectrumY := y + rows; spectrumY < h-1 {
		m.drawAudioPanel(b, 0, spectrumY, m.width, h-1-spectrumY)
	}
	m.drawFullscreenMetadata(b, y+rows-2)
	m.drawBottomBar(b)
}
func (m *model) drawOverlay(b uv.Screen) { m.drawInteraction(b) }

func (m *model) imageFrame() string {
	if m.imagePlacement() == "" {
		return ""
	}
	x, y, cols, rows := m.artRect()
	return kittyFrame(x, y, cols, rows, m.image.png)
}
func artSize(maxW, maxH, pxW, pxH int) (int, int) {
	if maxW < 1 || maxH < 1 || pxW < 1 || pxH < 1 {
		return 0, 0
	}
	// Approximate terminal pixel aspect: one cell is twice as tall as wide.
	cols := min(maxW, max(1, pxW*maxH*2/pxH))
	rows := min(maxH, max(1, pxH*cols/(pxW*2)))
	return cols, rows
}
