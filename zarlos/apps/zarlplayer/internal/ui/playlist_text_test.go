package ui_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestPlaylistMarkupIsPlainDisplayText(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`<a href="spotify:track:ignored">Mixed CASE</a> &amp; more`, "Mixed CASE & more"},
		{"<p>one</p><p>two<br>three&nbsp;four</p>", "one two three four"},
		{`<?xml version="1.0"?><cover><!--hidden--><text>東京 🌙</text></cover>`, "東京 🌙"},
		{`safe<script>alert('never run')</script><style>body{}</style> text`, "safe text"},
		{"a < b and love <3", "a < b and love <3"},
		{"&lt;b&gt;literal&lt;/b&gt;", "<b>literal</b>"},
		{"AC/DC &amp; Friends", "AC/DC & Friends"},
		{"broken <a href=\"", "broken"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			s := &driverService{library: []music.Playlist{{ID: "spotify:playlist:markup", Name: tc.raw, Description: tc.raw}}}
			d := newDriver(t, s, ui.Options{})
			d.resize(100, 30)
			if !strings.Contains(d.view(), tc.want) {
				t.Fatalf("title %q missing %q: %s", tc.raw, tc.want, d.view())
			}
			d.key("enter")
			if !strings.Contains(d.view(), tc.want) {
				t.Fatalf("preview missing %q: %s", tc.want, d.view())
			}
			if s.library[0].Name != tc.raw || s.library[0].Description != tc.raw {
				t.Fatal("display conversion mutated provider metadata")
			}
		})
	}
	for _, raw := range []string{strings.Repeat("東京🌙 ", 10000), "\xff" + strings.Repeat("x", 20000)} {
		d := newDriver(t, &driverService{library: []music.Playlist{{ID: "spotify:playlist:long", Name: raw}}}, ui.Options{})
		d.resize(100, 30)
		view := d.view()
		if !utf8.ValidString(view) || strings.Contains(view, strings.Repeat("x", 100)) {
			t.Fatal("unbounded or invalid display")
		}
	}
}

func TestPlaylistMarkupDisplayDoesNotChangeStoredMetadata(t *testing.T) {
	original := music.Playlist{ID: "spotify:playlist:0123456789012345678901", Name: "<b>Mix CASE</b>", Description: `<a href="https://ignored.invalid/">Real description</a> &amp; more`, Tracks: []music.Track{{URI: "spotify:track:one", Title: "Love <3", Artist: "Artist CASE", Album: "Album <3"}}}
	s := &driverService{library: []music.Playlist{original}}
	d := newDriver(t, s, ui.Options{})
	d.resize(100, 30)
	d.has("Mix CASE")
	if strings.Contains(d.view(), "<b>") {
		t.Fatal("raw title markup")
	}
	// Selection preview and opened track page are both reached through public keys.
	d.key("enter")
	d.has("Love <3")
	if strings.Contains(d.view(), "&amp;") || strings.Contains(d.view(), "<a href") {
		t.Fatal("raw description markup")
	}
	if s.library[0].Name != original.Name || s.library[0].Description != original.Description {
		t.Fatal("provider metadata mutated")
	}
	d.has("Love <3", "Album <3")
}
