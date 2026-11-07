package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type unsafeLogIDEngine struct {
	*fixtureEngine
	id string
}

func (e *unsafeLogIDEngine) ProviderID() string { return e.id }

func TestProviderLogLabelsAndSourceProvenance(t *testing.T) {
	// Exercise the same production diagnostic constructor for read kinds whose
	// current storage path can legitimately return a local rather than wire layer.
	for _, tc := range []struct {
		kind                 music.Kind
		component, operation string
	}{
		{music.TRACK, "alternative", "get track"},
		{music.ALBUM, "alternative", "get album"},
		{music.ARTIST, "alternative", "get artist"},
		{music.COLLECTION, "provider", "get collection"},
	} {
		entry := service.ProviderDiagnostic(tc.kind, "alternative")
		if entry.Component != tc.component || entry.Operation != tc.operation || entry.Layer != music.Provider || entry.Message != "provider retrieval completed" {
			t.Fatalf("provider diagnostic for %s: %+v", tc.kind, entry)
		}
	}
	f := newServiceFixture(t)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	e := &unsafeLogIDEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, id: "alternative"}
	s := service.New(t.Context(), f.store, e, f.dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	album := externalAlbumFixture()
	e.resolve = func(context.Context, string) (music.Playlist, error) { return album, nil }
	r, err := s.Get(t.Context(), music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil || r.State.Layer != music.Provider {
		t.Fatalf("provider album: %+v %v", r, err)
	}
	retry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	stale := album
	stale.FetchedAt, stale.NextCheck = time.Now().Add(-time.Hour), time.Now().Add(-time.Minute)
	if err := f.store.Put(t.Context(), "a", stale); err != nil {
		t.Fatal(err)
	}
	e.resolve = func(context.Context, string) (music.Playlist, error) {
		return music.Playlist{}, &music.ProviderHTTPError{Status: 503, RetryAt: retry}
	}
	r, err = s.Get(t.Context(), music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata | music.Tracks, Policy: music.Revalidate})
	if err != nil || r.State.RefreshProblem == nil {
		t.Fatalf("provider failure: %+v %v", r, err)
	}
	logs, err := s.Get(t.Context(), music.LOGS, "runtime", music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	seenSuccess, seenFailure := false, false
	for _, entry := range logs.Value.(music.LogDetails).Entries {
		if entry.Component == "spotify" || strings.Contains(entry.Component, "secret") {
			t.Fatalf("unsafe component: %+v", entry)
		}
		if entry.Operation == "get album" && entry.Layer == music.Provider && entry.Component == "alternative" {
			seenSuccess = true
		}
		if entry.Operation == "get album" && entry.HTTPStatus == 503 {
			if entry.Component != "provider" || !entry.RetryAt.Equal(retry) || !entry.Cached {
				t.Fatalf("failure attribution: %+v", entry)
			}
			seenFailure = true
		}
	}
	if !seenSuccess || !seenFailure {
		t.Fatalf("missing provider events: %+v", logs.Value)
	}
}

func TestProviderLogIdentifierSanitization(t *testing.T) {
	for _, id := range []string{"", "Alternative", "secret/token", strings.Repeat("a", 33)} {
		t.Run(id, func(t *testing.T) {
			f := newServiceFixture(t)
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			e := &unsafeLogIDEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, id: id}
			s := service.New(t.Context(), f.store, e, f.dir, "a")
			t.Cleanup(func() {
				if err := s.Close(); err != nil && !errors.Is(err, context.Canceled) {
					t.Error(err)
				}
			})
			e.resolve = func(context.Context, string) (music.Playlist, error) { return externalAlbumFixture(), nil }
			r, err := s.Get(t.Context(), music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata | music.Tracks})
			if err != nil || r.State.Layer != music.Provider {
				t.Fatalf("provider result: %+v %v", r, err)
			}
			logs, err := s.Get(t.Context(), music.LOGS, "runtime", music.Query{})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, entry := range logs.Value.(music.LogDetails).Entries {
				if entry.Operation == "get album" && entry.Layer == music.Provider {
					found = true
					if entry.Component != "provider" {
						t.Fatalf("%q: %+v", id, entry)
					}
				}
			}
			if !found {
				t.Fatalf("missing provider completion for %q: %+v", id, logs.Value)
			}
		})
	}
}

func TestProviderLogKindsThroughGet(t *testing.T) {
	for _, tc := range []struct {
		name      string
		kind      music.Kind
		id        string
		q         music.Query
		component string
		fail      bool
	}{
		{"track failure", music.TRACK, "spotify:track:0123456789ABCDEFGHIJKL", music.Query{Parts: music.Metadata}, "provider", false},
		{"collection failure", music.COLLECTION, "saved", music.Query{Parts: music.Metadata}, "provider", false},
		{"artist completion", music.ARTIST, catalogFixtureArtist, music.Query{Parts: music.Metadata | music.ArtistAlbumsPart, Policy: music.Revalidate}, "alternative", false},
		{"artist failure", music.ARTIST, catalogFixtureArtist, music.Query{Parts: music.Metadata | music.ArtistAlbumsPart, Policy: music.Revalidate}, "provider", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture(t)
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			e := &diagnosticParityEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}}
			s := service.New(t.Context(), f.store, e, f.dir, "a")
			t.Cleanup(func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			})
			if tc.kind == music.ARTIST {
				if err := s.EnableSavedLibrary(&diagnosticParityLibrary{fail: tc.fail}); err != nil {
					t.Fatal(err)
				}
			}
			result, getErr := s.Get(t.Context(), tc.kind, tc.id, tc.q)
			if tc.kind == music.ARTIST && !tc.fail && (getErr != nil || result.State.Layer != music.Provider) {
				t.Fatalf("artist provider result: %+v %v", result, getErr)
			}
			if tc.kind == music.TRACK && getErr == nil {
				t.Fatal("expected track provider failure")
			}
			logs, err := s.Get(t.Context(), music.LOGS, "runtime", music.Query{})
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range logs.Value.(music.LogDetails).Entries {
				if entry.Operation == "get "+string(tc.kind) && entry.Component == tc.component {
					if (tc.kind == music.TRACK || tc.fail) && entry.HTTPStatus != 503 {
						t.Fatalf("provider status: %+v", entry)
					}
					if tc.kind == music.ARTIST && !tc.fail && entry.Layer != music.Provider {
						t.Fatalf("provider layer: %+v", entry)
					}
					return
				}
			}
			t.Fatalf("missing %s/%s: %+v", tc.kind, tc.component, logs.Value)
		})
	}
}
