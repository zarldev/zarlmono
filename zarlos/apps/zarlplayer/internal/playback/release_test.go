package playback_test

import (
	"testing"

	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func dateInt(v int32) *int32      { return &v }
func dateString(v string) *string { return &v }

func TestMetadataRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		date *metadata.Date
		want string
	}{
		{"nil", nil, ""},
		{"empty", &metadata.Date{}, ""},
		{"year", &metadata.Date{Year: dateInt(2024)}, "2024"},
		{"month", &metadata.Date{Year: dateInt(2024), Month: dateInt(2)}, "2024-02"},
		{"leap", &metadata.Date{Year: dateInt(2024), Month: dateInt(2), Day: dateInt(29)}, "2024-02-29"},
		{"not leap", &metadata.Date{Year: dateInt(2023), Month: dateInt(2), Day: dateInt(29)}, ""},
		{"invalid day", &metadata.Date{Year: dateInt(2024), Month: dateInt(4), Day: dateInt(31)}, ""},
		{"missing month", &metadata.Date{Year: dateInt(2024), Day: dateInt(1)}, ""},
		{"missing year", &metadata.Date{Month: dateInt(1)}, ""},
		{"zero year", &metadata.Date{Year: dateInt(0)}, ""},
		{"invalid month", &metadata.Date{Year: dateInt(2024), Month: dateInt(13)}, ""},
		{"zero day", &metadata.Date{Year: dateInt(2024), Month: dateInt(1), Day: dateInt(0)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := playback.TrackFromMetadata("spotify:track:fixture", &metadata.Track{Album: &metadata.Album{Date: tc.date}}).Released
			if got != tc.want {
				t.Fatalf("release = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTrackFromMetadataRelease(t *testing.T) {
	m := &metadata.Track{
		Name:   dateString("Title"),
		Album:  &metadata.Album{Name: dateString("Album"), Label: dateString("Label"), Date: &metadata.Date{Year: dateInt(2001), Month: dateInt(9)}},
		Artist: []*metadata.Artist{{Name: dateString("Artist")}},
	}
	got := playback.TrackFromMetadata("spotify:track:fixture", m)
	if got.Title != "Title" || got.Artist != "Artist" || got.Album != "Album" || got.Label != "Label" || got.Released != "2001-09" {
		t.Fatalf("provider track: %+v", got)
	}
	got = playback.TrackFromMetadata("spotify:track:empty", &metadata.Track{})
	if got.Label != "" || got.Released != "" {
		t.Fatalf("empty provider track: %+v", got)
	}
}
