package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestGetProblemPreservesAbsoluteRetryWithoutProviderText(t *testing.T) {
	for _, tc := range []struct {
		name              string
		cooldown, present bool
	}{{"live", false, true}, {"cooldown", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture(t)
			ctx := t.Context()
			album := externalAlbumFixture()
			album.FetchedAt, album.NextCheck = time.Now().Add(-time.Hour), time.Now().Add(-time.Minute)
			if err := f.store.Put(ctx, "a", album); err != nil {
				t.Fatal(err)
			}
			at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
			raw := "https://example.invalid/?token=secret raw-provider-body"
			f.engine.resolve = func(context.Context, string) (music.Playlist, error) {
				return music.Playlist{}, fmt.Errorf("%s: %w", raw, &libraryauth.HTTPError{Status: 429, RetryAt: at, RetryAfter: time.Minute, RetryAfterPresent: tc.present, FromCooldown: tc.cooldown, Operation: "saved albums"})
			}
			q := music.Query{Policy: music.Revalidate, Parts: music.Metadata | music.Tracks}
			r, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
			if err != nil || r.State.RefreshProblem == nil {
				t.Fatalf("result: %+v %v", r, err)
			}
			p := r.State.RefreshProblem
			if p.HTTPStatus != 429 || !p.RetryAt.Equal(at) || p.RetryAfterPresent != tc.present || p.FromCooldown != tc.cooldown || p.Operation != "saved albums" || p.Category != "provider" {
				t.Fatalf("problem: %+v", p)
			}
			b, err := json.Marshal(p)
			if err != nil || strings.Contains(string(b), "secret") || strings.Contains(string(b), "example.invalid") || strings.Contains(string(b), "raw-provider-body") {
				t.Fatalf("unsafe problem: %s %v", b, err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(b, &fields); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"Status", "Category", "HTTPStatus", "RetryAt", "Provenance", "Operation", "FromCooldown", "RetryAfterPresent"} {
				if _, ok := fields[name]; !ok {
					t.Fatalf("missing compatibility field %s: %s", name, b)
				}
			}
			logs, err := f.Get(ctx, music.LOGS, "runtime", music.Query{})
			if err != nil {
				t.Fatal(err)
			}
			b, err = json.Marshal(logs.Value)
			if err != nil || strings.Contains(string(b), raw) {
				t.Fatalf("unsafe logs: %s %v", b, err)
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := f.Get(cancelled, music.ALBUM, externalAlbum, q); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled get: %v", err)
			}
		})
	}
}

func TestRefreshProblemFiltersUntrustedDiagnostics(t *testing.T) {
	at := time.Now().Add(time.Hour)
	raw := "https://example.invalid/?token=secret raw-provider-body"
	malicious := service.RefreshProblem(&libraryauth.HTTPError{Status: 429, Operation: raw}, at)
	if malicious.Operation != "" {
		t.Fatalf("untrusted operation: %+v", malicious)
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		if p := service.RefreshProblem(err, time.Time{}); p.Category != "canceled" || p.HTTPStatus != 0 {
			t.Fatalf("cancel: %+v", p)
		}
	}
	generic := service.RefreshProblem(errors.New("invalid JSON: "+raw), time.Time{})
	if generic.Category != "provider" || generic.HTTPStatus != 0 {
		t.Fatalf("json: %+v", generic)
	}
	b, err := json.Marshal(generic)
	if err != nil || strings.Contains(string(b), "secret") || strings.Contains(string(b), "example.invalid") || strings.Contains(string(b), "raw-provider-body") {
		t.Fatalf("unsafe generic problem: %s %v", b, err)
	}
}

func TestGetSavedCollectionFreshMemoryReportsSharedCooldown(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	q := music.Query{Parts: music.Metadata}
	if err := f.store.PutCatalog(ctx, "a", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"artists", "albums"} {
		if err := f.store.PutSavedCatalog(ctx, "a", kind, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.EnableSavedLibrary(&catalogFixture429Access{}); err != nil {
		t.Fatal(err)
	}
	first, err := f.Get(ctx, music.COLLECTION, "saved", q)
	if err != nil || first.Value == nil {
		t.Fatalf("prime: %+v %v", first, err)
	}
	at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	if err := f.store.PutRequestState(ctx, "a", "spotify-library", "api", 429, at); err != nil {
		t.Fatal(err)
	}
	result, err := f.Get(ctx, music.COLLECTION, "saved", q)
	if err != nil || result.Value == nil || result.State.Layer != music.Memory || result.State.RefreshProblem == nil || result.State.RefreshProblem.HTTPStatus != 429 || !result.State.RefreshProblem.RetryAt.Equal(at) || !result.State.RefreshProblem.FromCooldown || result.State.RefreshProblem.RetryAfterPresent {
		t.Fatalf("cached collection: %+v %v", result, err)
	}
}
