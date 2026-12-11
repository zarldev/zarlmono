package library_test

import (
	"context"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCorruptTrackObjectsMissWithoutLosingNeighbors(t *testing.T) {
	s := testStoreDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	good, bad := "spotify:track:good", "spotify:track:bad"
	// A public metadata read initializes the schema before injecting corrupt rows.
	if _, err := s.GetTrackMetadata(ctx, "a", []string{good}); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano()
	for _, row := range []struct{ account, uri, payload string }{
		{"a", good, `{"uri":"spotify:track:good","title":"good"}`},
		{"a", bad, `{"uri":"spotify:track:other","title":"poison"}`},
		{"b", bad, `{"uri":"spotify:track:bad","title":"other account"}`},
	} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO track_metadata(account,uri,payload,checked_at,last_access) VALUES(?,?,?,?,?)`, row.account, row.uri, row.payload, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GetTrackMetadata(ctx, "a", []string{bad, good})
	if err != nil || len(got) != 1 || got[good].Track.Title != "good" {
		t.Fatalf("batch: %+v %v", got, err)
	}
	other, err := s.GetTrackMetadata(ctx, "b", []string{bad})
	if err != nil || other[bad].Track.Title != "other account" {
		t.Fatalf("isolation: %+v %v", other, err)
	}
	for _, payload := range []string{`{`, `null`, `{"uri":"spotify:episode:bad"}`} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO track_metadata(account,uri,payload,checked_at,last_access) VALUES(?,?,?,?,?)`, "a", bad, payload, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		got, err = s.GetTrackMetadata(ctx, "a", []string{good, bad})
		if err != nil || len(got) != 1 || got[good].Track.Title != "good" {
			t.Fatalf("corrupt %q: %+v %v", payload, got, err)
		}
	}
	if err := s.PutTrackMetadata(ctx, "a", []music.Track{{URI: bad, Title: "repaired"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetTrackMetadata(ctx, "a", []string{good, bad})
	if err != nil || len(got) != 2 || got[bad].Track.Title != "repaired" || got[good].Track.Title != "good" {
		t.Fatalf("repair: %+v %v", got, err)
	}
}
