package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func searchRequests(s *retrievalUIService) []retrievalCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var calls []retrievalCall
	for _, call := range s.calls {
		if call.kind == music.COLLECTION && (call.id == "search" || call.id == music.CatalogSearchID) {
			calls = append(calls, call)
		}
	}
	return calls
}

func submitSearch(d *driver, query string) {
	d.t.Helper()
	d.key("s")
	d.run(d.send(tea.KeyPressMsg{Text: query}))
	d.key("enter")
}

func assertLocalSearch(t *testing.T, s *retrievalUIService, query string) {
	t.Helper()
	calls := searchRequests(s)
	if len(calls) != 1 || calls[0].id != "search" || calls[0].query.Search != query || calls[0].query.Policy != music.LocalOnly || calls[0].query.Parts != music.Metadata || calls[0].query.Offset != 0 {
		t.Fatalf("want one local-only metadata search for %q: %+v", query, calls)
	}
}

func TestSearchLibraryMatchesEveryColumnBeforeReadingCache(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		focus       int
		want        []string
		absent      string
	}{
		{"playlist from albums", "night mix", 2, []string{"Night Mix"}, "Aurora"},
		{"artist from playlists", "aUrOrA", 0, []string{"Aurora", "Moon"}, "Night Mix"},
		{"album from artists", "moon", 1, []string{"Moon"}, "Night Mix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &retrievalUIService{driverService: driverService{
				library: []music.Playlist{{ID: "playlist-night", Name: "Night Mix"}},
				collections: music.Collections{
					Artists:     []music.SavedItem{{ID: "artist-aurora", Name: "Aurora"}},
					Albums:      []music.SavedItem{{ID: "album-moon", Name: "Moon", Artist: "Aurora", ArtistIDs: []string{"artist-aurora"}}},
					ArtistState: "ready", AlbumState: "ready",
				},
			}}
			d := publicSession(t, s)
			for range tc.focus {
				d.key("tab")
			}
			submitSearch(d, tc.query)
			d.has(tc.want...)
			if strings.Contains(d.view(), tc.absent) || len(searchRequests(s)) != 0 {
				t.Fatalf("saved match did not remain a pure home filter: requests=%+v\n%s", searchRequests(s), d.view())
			}
			d.key("/")
			d.has("search · local first", "> "+tc.query+"▏")
			d.key("esc")
			d.has(tc.want...)
			// Blank submission clears the filter without consulting either source.
			d.key("s")
			for range len([]rune(tc.query)) {
				d.key("backspace")
			}
			d.key("enter")
			d.has("Night Mix", "Aurora", "Moon")
			if len(searchRequests(s)) != 0 {
				t.Fatalf("clearing home filter searched: %+v", searchRequests(s))
			}
		})
	}
}

func TestSearchCachedTracksKeepSourceHistoryAndQuery(t *testing.T) {
	for _, origin := range []string{"library", "playlist", "queue"} {
		t.Run(origin, func(t *testing.T) {
			s := &retrievalUIService{driverService: driverService{
				library:  []music.Playlist{{ID: "origin-playlist", Name: "Origin Playlist", Tracks: []music.Track{{URI: "origin-track", Title: "Origin Song"}}}},
				playback: music.Playback{Queue: []music.Track{{URI: "queue-track", Title: "Queue Song"}}},
			}}
			s.set(music.COLLECTION, "search", music.Result{
				Value: music.CollectionDetails{Tracks: []music.Track{
					{URI: "unavailable:old", Title: "Unavailable or unsupported playlist item"},
					{URI: "cached-track", Title: "Cached Needle"},
				}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata},
			})
			d := publicSession(t, s)
			switch origin {
			case "playlist":
				d.key("enter")
			case "queue":
				d.pulse()
				d.key("q")
			}
			d.key("s")
			d.has("> ▏") // Unrelated pages do not inherit a prior search query.
			d.key("needle")
			d.key("enter")
			d.has("saved search", "Cached Needle")
			assertLocalSearch(t, s, "needle")
			if strings.Contains(d.view(), "Unavailable or unsupported playlist item") {
				t.Fatal("unsupported local row remained browsable")
			}
			d.key("/")
			d.has("search · local first", "> needle▏")
			d.key("esc")
			d.key("q")
			d.key("backspace")
			d.has("saved search", "Cached Needle")
			d.key("e")
			if len(s.actions) != 1 || s.actions[0].Track.URI != "cached-track" {
				t.Fatalf("restored cached selection: %+v", s.actions)
			}
			d.key("backspace")
			switch origin {
			case "library":
				d.has("playlists", "Origin Playlist")
			case "playlist":
				d.has("Origin Playlist", "Origin Song")
			case "queue":
				d.has("queue", "Queue Song")
			}
			assertLocalSearch(t, s, "needle")
		})
	}
}

func TestSearchLocalMissStartsMixedCatalogOnlyAfterLocalResult(t *testing.T) {
	for _, unsupportedOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "unsupported only"}[unsupportedOnly], func(t *testing.T) {
			d, s := catalogFixture(t)
			if unsupportedOnly {
				s.set(music.COLLECTION, "search", music.Result{Value: music.CollectionDetails{Tracks: []music.Track{{URI: "unavailable:old", Title: "Unavailable or unsupported playlist item"}}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata}})
			}
			d.key("s")
			d.key("unsaved")
			local := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
			if local == nil {
				t.Fatal("submission did not schedule local lookup")
			}
			localResult := local()
			assertLocalSearch(t, s, "unsaved")
			fallback := d.send(localResult)
			if fallback == nil {
				t.Fatal("honest empty local result did not schedule catalog fallback")
			}
			// Merely receiving the local result must not execute provider I/O.
			assertLocalSearch(t, s, "unsaved")
			d.run(fallback)
			d.has("Unsaved Singer", "Unsaved Record", "Unsaved Song")
			calls := searchRequests(s)
			if len(calls) != 2 || calls[0].id != "search" || calls[1].id != music.CatalogSearchID || calls[1].query.Search != "unsaved" || calls[1].query.Policy != music.PreferLocal || calls[1].query.Offset != 0 || calls[1].query.Parts != music.Metadata {
				t.Fatalf("local then typed mixed-catalog requests: %+v", calls)
			}
			d.key("s")
			d.has("> unsaved▏")
			d.key("esc")
			d.key("backspace")
			d.has("playlists")
		})
	}
}

func TestSearchAliasAndMenuSubmitSameLocalFirstWorkflow(t *testing.T) {
	for _, opener := range []string{"s", "/", "menu"} {
		for _, cachedHit := range []bool{false, true} {
			name := "miss"
			if cachedHit {
				name = "cached hit"
			}
			t.Run(opener+"/"+name, func(t *testing.T) {
				d, s := catalogFixture(t)
				if cachedHit {
					s.set(music.COLLECTION, "search", music.Result{Value: music.CollectionDetails{Tracks: []music.Track{{URI: "cached-track", Title: "Cached Unsaved"}}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata}})
				}
				if opener == "menu" {
					d.key("m")
					d.key("end")
					d.key("enter")
				} else {
					d.key(opener)
				}
				d.has("> ▏")
				d.key("unsaved")
				d.key("enter")
				if cachedHit {
					d.has("saved search", "Cached Unsaved")
					assertLocalSearch(t, s, "unsaved")
				} else {
					d.has("Unsaved Singer", "Unsaved Record", "Unsaved Song")
					calls := searchRequests(s)
					if len(calls) != 2 || calls[0].id != "search" || calls[0].query.Policy != music.LocalOnly || calls[1].id != music.CatalogSearchID || calls[1].query.Policy != music.PreferLocal || calls[1].query.Search != "unsaved" || calls[1].query.Offset != 0 || calls[1].query.Parts != music.Metadata {
						t.Fatalf("%s bypassed the shared local-first workflow: %+v", opener, calls)
					}
				}
			})
		}
	}
}

func TestSearchLocalFailureNeverFallsBack(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result music.Result
		err    error
	}{
		{"read error", music.Result{}, errors.New("local search unavailable")},
		{"authorization", music.Result{}, music.ErrLibraryAuthorizationRequired},
		{"unsupported error", music.Result{}, music.ErrUnsupported},
		{"wrong entity", music.Result{Value: music.CatalogPage{}, State: music.ReadState{State: music.Ready}}, nil},
		{"unavailable", music.Result{Value: music.CollectionDetails{}, State: music.ReadState{State: music.Unavailable}}, nil},
		{"refresh problem", music.Result{Value: music.CollectionDetails{}, State: music.ReadState{State: music.Stale, RefreshProblem: &music.Problem{HTTPStatus: 429}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, s := catalogFixture(t)
			s.mu.Lock()
			s.snapshots[music.COLLECTION]["search"] = retrievalSnapshot{result: tc.result, err: tc.err}
			s.mu.Unlock()
			submitSearch(d, "unsaved")
			assertLocalSearch(t, s, "unsaved")
			if strings.Contains(d.view(), "Unsaved Singer") {
				t.Fatalf("local failure published a provider page:\n%s", d.view())
			}
			for range 2 {
				d.pulse()
			}
			assertLocalSearch(t, s, "unsaved")
		})
	}
}

func TestSearchBlankCancelAndInvalidInputNeverRead(t *testing.T) {
	for _, opener := range []string{"s", "/", "menu"} {
		for _, tc := range []struct{ name, input string }{
			{"blank", ""}, {"whitespace", "   "}, {"oversized", strings.Repeat("x", 513)},
			{"control", "ab\x00cd"}, {"newline", "ab\ncd"}, {"invalid UTF-8", "ab\xffcd"},
		} {
			t.Run(opener+"/"+tc.name, func(t *testing.T) {
				d, s := catalogFixture(t)
				if opener == "menu" {
					d.key("m")
					d.key("end")
					d.has("▸ Search")
					if strings.Contains(d.view(), "Search Spotify catalog") {
						t.Fatal("menu still advertises a separate catalog workflow")
					}
					d.key("enter")
				} else {
					d.key(opener)
				}
				d.run(d.send(tea.KeyPressMsg{Text: tc.input}))
				d.key("enter")
				if len(searchRequests(s)) != 0 {
					t.Fatalf("invalid or blank input dispatched: %+v", searchRequests(s))
				}
			})
		}
		t.Run(opener+"/cancel", func(t *testing.T) {
			d, s := catalogFixture(t)
			if opener == "menu" {
				d.key("m")
				d.key("end")
				d.key("enter")
			} else {
				d.key(opener)
			}
			d.key("unsaved")
			d.key("esc")
			if len(searchRequests(s)) != 0 {
				t.Fatalf("cancel dispatched search: %+v", searchRequests(s))
			}
		})
	}
}

func TestSearchBindingsAndMenuKeepAllTextKeysInOneEditor(t *testing.T) {
	for _, opener := range []string{"s", "/", "menu"} {
		t.Run(opener, func(t *testing.T) {
			d, s := catalogFixture(t)
			d.key("f")
			if opener == "menu" {
				d.key("m")
				d.key("end")
				d.has("▸ Search")
				if strings.Contains(d.view(), "Search Spotify catalog") {
					t.Fatal("menu still advertises a separate catalog workflow")
				}
				d.key("enter")
			} else {
				d.key(opener)
			}
			d.has("search · local first", "Enter search · Esc cancel")
			const text = "s/lcqsafmdhnpxretvy"
			for _, r := range text {
				if cmd := d.send(tea.KeyPressMsg{Text: string(r)}); cmd != nil {
					t.Fatalf("text %q scheduled work in %s editor", r, opener)
				}
			}
			d.has("> " + text + "▏")
			d.key("esc")
			if opener == "menu" {
				d.has("settings / actions")
				d.key("esc")
			}
			d.has("░░░")
			if len(searchRequests(s)) != 0 || len(s.actions) != 0 {
				t.Fatalf("typing/cancel escaped editor: requests=%+v actions=%+v", searchRequests(s), s.actions)
			}
		})
	}
}

func TestSearchLateLocalResultCannotPublishOrStartCatalog(t *testing.T) {
	for _, localHit := range []bool{false, true} {
		for _, invalidate := range []string{"navigate", "new editor", "new search", "account snapshot", "account tick"} {
			t.Run(map[bool]string{false: "miss", true: "hit"}[localHit]+"/"+invalidate, func(t *testing.T) {
				d, s := catalogFixture(t)
				if localHit {
					s.set(music.COLLECTION, "search", music.Result{Value: music.CollectionDetails{Tracks: []music.Track{{URI: "old-track", Title: "Old Private Hit"}}}, State: music.ReadState{State: music.Ready}})
				}
				d.key("s")
				d.key("old")
				pending := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
				if pending == nil {
					t.Fatal("missing local command")
				}
				late := pending()
				assertLocalSearch(t, s, "old")
				switch invalidate {
				case "navigate":
					d.key("q")
				case "new editor":
					d.key("s")
					d.key("esc")
				case "new search":
					s.set(music.COLLECTION, "search", music.Result{Value: music.CollectionDetails{Tracks: []music.Track{{URI: "new-track", Title: "New Hit"}}}, State: music.ReadState{State: music.Ready}})
					submitSearch(d, "new")
					d.has("New Hit")
				case "account snapshot", "account tick":
					s.playback.Account = "different-account"
					if invalidate == "account tick" {
						d.pulse()
					}
				}
				d.run(d.send(late))
				if len(s.requests(music.COLLECTION, music.CatalogSearchID)) != 0 || strings.Contains(d.view(), "Old Private Hit") {
					t.Fatalf("invalidated local result published or started provider fallback: requests=%+v\n%s", searchRequests(s), d.view())
				}
				if invalidate == "new search" {
					d.has("New Hit")
				}
			})
		}
	}
}

func TestSearchHelpAdvertisesLocalFirstCanonicalKey(t *testing.T) {
	d, _ := catalogFixture(t)
	d.key("h")
	var pages strings.Builder
	for range 15 {
		pages.WriteString(d.view())
		d.key("pgdown")
	}
	text := strings.ToLower(strings.Join(strings.Fields(pages.String()), " "))
	hasLocalFirst := strings.Contains(text, "local first") || strings.Contains(text, "local-first")
	if !strings.Contains(text, "s search") || !hasLocalFirst {
		t.Fatalf("Help does not advertise s as local-first search: %s", text)
	}
	if strings.Contains(text, "s saved search") || strings.Contains(text, "/ catalog search") {
		t.Fatal("Help still advertises separate saved/catalog search workflows")
	}
}

type searchAuthorizationService struct {
	retrievalUIService
	attempted chan string
}

func (s *searchAuthorizationService) AuthorizeSavedLibrary(context.Context, func(string)) error {
	s.attempted <- "saved library"
	return nil
}

func (s *searchAuthorizationService) Connect(context.Context, string, func(music.AuthCode)) error {
	s.attempted <- "playback"
	return nil
}

func TestSearchAuthorizationRequirementNeverStartsAuthorization(t *testing.T) {
	for _, failAt := range []string{"local", "catalog"} {
		t.Run(failAt, func(t *testing.T) {
			s := &searchAuthorizationService{attempted: make(chan string, 4)}
			catalogLocalMiss(&s.retrievalUIService)
			id := "search"
			if failAt == "catalog" {
				id = music.CatalogSearchID
			}
			s.set(music.COLLECTION, id, music.Result{})
			s.mu.Lock()
			s.snapshots[music.COLLECTION][id] = retrievalSnapshot{err: music.ErrLibraryAuthorizationRequired}
			s.mu.Unlock()
			d := retrievalSession(t, s)
			submitSearch(d, "unsaved")
			d.has("m → Authorize saved library")
			// Session.Close joins any authorization worker, so the negative
			// assertion cannot pass merely because its goroutine has not run yet.
			d.model.(interface{ Close() }).Close()
			select {
			case attempted := <-s.attempted:
				t.Fatalf("search automatically started %s authorization", attempted)
			default:
			}
		})
	}
}
