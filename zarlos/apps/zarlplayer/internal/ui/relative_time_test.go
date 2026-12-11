package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestRelativeAdded(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		age  time.Duration
		want string
	}{
		{"now", 0, "just now"},
		{"seconds", 58 * time.Second, "just now"},
		{"minute", 61 * time.Second, "1m ago"},
		{"minutes", 59*time.Minute + 58*time.Second, "59m ago"},
		{"hour", time.Hour + time.Second, "1h ago"},
		{"hours", 23*time.Hour + 59*time.Minute + 58*time.Second, "23h ago"},
		{"day", 24*time.Hour + time.Second, "1d ago"},
		{"days", 6*24*time.Hour + 23*time.Hour + 58*time.Minute, "6d ago"},
		{"week", 7*24*time.Hour + time.Second, "1w ago"},
		{"weeks", 29*24*time.Hour + 23*time.Hour + 58*time.Minute, "4w ago"},
		{"month", 30*24*time.Hour + time.Second, "1mo ago"},
		{"months", 364*24*time.Hour + 23*time.Hour + 58*time.Minute, "12mo ago"},
		{"year at 365 days", 365*24*time.Hour + time.Second, "1y ago"},
		{"years", 2*365*24*time.Hour + time.Second, "2y ago"},
		{"future seconds", -58 * time.Second, "just now"},
		{"future minute", -61 * time.Second, "in 1m"},
		{"future hours", -3*time.Hour - time.Second, "in 3h"},
		{"future days", -2*24*time.Hour - time.Second, "in 2d"},
		{"future weeks", -14*24*time.Hour - time.Second, "in 2w"},
		{"future months", -60*24*time.Hour - time.Second, "in 2mo"},
		{"future years", -2*365*24*time.Hour - time.Second, "in 2y"},
		{"zero time", 0, "—"},
		{"same instant in another zone", 0, "just now"},
	}
	tracks := make([]music.Track, len(cases)+2)
	for i, tc := range cases {
		added := now.Add(-tc.age)
		switch tc.name {
		case "zero time":
			added = time.Time{}
		case "same instant in another zone":
			added = added.In(time.FixedZone("east", 5*3600))
		}
		tracks[i] = music.Track{Title: fmt.Sprintf("age-%02d", i), AddedAt: added}
	}
	tracks[len(cases)] = music.Track{Title: "ancient time", AddedAt: time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)}
	tracks[len(cases)+1] = music.Track{Title: "distant future", AddedAt: time.Date(1000000, 1, 1, 0, 0, 0, 0, time.UTC)}
	service := &driverService{library: []music.Playlist{{ID: "dated", Name: "Dated", Tracks: tracks}}}
	d := newDriver(t, service, ui.Options{})
	d.resize(110, 45)
	d.key("enter")
	view := d.view()
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, line := range strings.Split(view, "\n") {
				if strings.Contains(line, fmt.Sprintf("age-%02d", i)) {
					if !strings.Contains(line, tc.want) {
						t.Fatalf("%q: missing relative age %q", line, tc.want)
					}
					if ansi.StringWidth(tc.want) > 10 {
						t.Fatalf("age exceeds column: %q", tc.want)
					}
					return
				}
			}
			t.Fatalf("track %q not rendered in dated table", tc.name)
		})
	}
	for _, title := range []string{"ancient time", "distant future"} {
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, title) {
				if ansi.StringWidth(line) != 110 {
					t.Fatalf("extreme date broke column layout in %q", line)
				}
				break
			}
		}
	}
}
