package ui_test

import (
	"context"
	"errors"
	"fmt"
	"html"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

// galleryScreen decodes the public View's ANSI styling into a bounded cell buffer.
func galleryScreen(view string, w, h int) uv.ScreenBuffer {
	b := uv.NewScreenBuffer(w, h)
	uv.NewStyledString(view).Draw(b, uv.Rect(0, 0, w, h))
	return b
}

type galleryService struct {
	driverService
	mu      sync.Mutex
	failure bool
}

func (f *galleryService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if kind == music.TRACK && q.Parts&music.LyricsPart != 0 {
		return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}, Lyrics: music.LyricsComponent{State: music.Ready, Document: music.Lyrics{TrackURI: id, Lines: []music.LyricLine{{Text: "city lights and quiet skies"}, {Text: "we follow the glow"}}}}}}, nil
	}
	if f.failure && kind == music.PLAYLIST {
		return music.Result{}, errors.New("synthetic fixture failure")
	}
	return f.driverService.Get(ctx, kind, id, q)
}

// These are cell-buffer fixtures, not a verification of Ghostty's native image protocol.
func TestVisualGallery(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	palette := os.Getenv("ZARL_FAMILY_GALLERY_THEME")
	if palette != "" {
		if _, ok := theme.ByName(palette); !ok {
			t.Fatalf("unknown gallery theme %q", palette)
		}
	}
	tracks := []music.Track{
		{URI: "spotify:track:gallery-one", Title: "Midnight Transit", Artist: "Aurora Vale", Album: "Blue Hour", DurationMS: 231000},
		{URI: "spotify:track:gallery-two", Title: "Paper Lanterns", Artist: "Aurora Vale", Album: "Blue Hour", DurationMS: 189000},
		{URI: "spotify:track:gallery-three", Title: "Warm Static", Artist: "Mira Sol", Album: "Afterglow", DurationMS: 205000},
	}
	for _, size := range []struct{ w, h int }{{40, 14}, {80, 24}, {100, 30}, {160, 45}, {70, 24}} {
		for _, scene := range []struct{ name, page, overlay, want string }{
			{"library", "Library", "", "Night Drive"},
			{"artist", "Artist", "", "Blue Hour"},
			{"tracks", "Tracks", "", "Paper Lanterns"},
			{"queue", "Queue", "", "Paper Lanterns"},
			{"f4", "Tracks", "art", "Aurora Vale - Blue Hour - Midnight Transit"},
			{"lyrics", "Tracks", "", "city lights"},
			{"search", "Library", "search", "> Aurora"},
			{"help", "Tracks", "help", "navigation"},
			{"menu", "Tracks", "menu", "settings / actions"},
			{"theme", "Tracks", "theme", "theme appearance"},
			{"error", "Tracks", "", "synthetic fixture failure"},
		} {
			t.Run(fmt.Sprintf("%s/%dx%d", scene.name, size.w, size.h), func(t *testing.T) {
				f := &galleryService{driverService: driverService{
					library:     []music.Playlist{{ID: "spotify:playlist:night", Name: "Night Drive", Tracks: tracks}, {ID: "spotify:playlist:quiet", Name: "Quiet Morning", Tracks: tracks[1:]}},
					collections: music.Collections{Artists: []music.SavedItem{{ID: "artist-aurora", Name: "Aurora Vale"}, {ID: "artist-mira", Name: "Mira Sol"}}, Albums: []music.SavedItem{{ID: "spotify:album:blue", Name: "Blue Hour", Artist: "Aurora Vale", ArtistIDs: []string{"artist-aurora"}}}, ArtistState: "ready", AlbumState: "ready"},
					playback:    music.Playback{Ready: true, Playing: true, Track: tracks[0], PositionMS: 68000, Queue: tracks[1:]},
				}}
				var model tea.Model
				if scene.name == "lyrics" {
					session, err := ui.NewSession(t.Context(), f, ui.Options{Theme: palette, DataDir: t.TempDir()})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(session.Close)
					model = session
				} else {
					model = ui.NewModel(t.Context(), f, ui.Options{Theme: palette, DataDir: t.TempDir()})
				}
				d := &driver{t: t, model: model}
				batch := d.model.Init()().(tea.BatchMsg)
				d.send(batch[0]())
				d.pulse() // Observe the playing snapshot on the public timer tick.
				d.resize(size.w, size.h)
				switch scene.page {
				case "Artist":
					d.key("tab")
					d.key("enter")
				case "Tracks":
					if scene.name == "error" {
						f.mu.Lock()
						f.failure = true
						f.mu.Unlock()
					}
					d.key("enter")
				case "Queue":
					d.key("q")
				}
				switch scene.name {
				case "f4":
					d.key("f")
				case "lyrics":
					d.key("y")
					waitForNavigationView(t, d, "city lights")
				case "search":
					d.key("s")
					for _, c := range "Aurora" {
						d.key(string(c))
					}
				case "help":
					d.key("h")
				case "menu":
					d.key("m")
				case "theme":
					d.key("ctrl+t")
				}
				b := galleryScreen(d.model.View().Content, size.w, size.h)
				var text strings.Builder
				for y := range size.h {
					width := 0
					for x := range size.w {
						c := b.CellAt(x, y)
						if c == nil {
							t.Fatalf("nil cell at %d,%d", x, y)
						}
						if c.Width < 0 || c.Width > size.w-x {
							t.Fatalf("invalid cell width %d at %d,%d", c.Width, x, y)
						}
						if c.Width > 0 {
							width += c.Width
							text.WriteString(c.Content)
						}
					}
					if width > size.w {
						t.Fatalf("row %d occupies %d cells, bound %d", y, width, size.w)
					}
					text.WriteByte('\n')
				}
				rendered := strings.ReplaceAll(text.String(), "▸▶", "▸ ")
				if size.w <= 80 && scene.name == "tracks" {
					scene.want = "Midnight Transit"
				}
				if size.w == 40 && scene.name == "f4" {
					scene.want = "Aurora Vale - Blue Hour - Midnight Trans"
				}
				if !strings.Contains(strings.ToLower(rendered), strings.ToLower(scene.want)) {
					t.Fatalf("missing %q in rendered cells:\n%s", scene.want, text.String())
				}
				if dir := os.Getenv("ZARLPLAYER_UI_GALLERY"); dir != "" {
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
					path := filepath.Join(dir, fmt.Sprintf("%s-%dx%d.html", scene.name, size.w, size.h))
					if err := os.WriteFile(path, []byte(galleryHTML(b, size.w, size.h, scene.name)), 0644); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func galleryRGB(c color.Color) string {
	if c == nil {
		return ""
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

// Render each actual cell, preserving foreground, background and bold attributes.
// Wide-cell continuation columns have no visible glyph of their own.
func galleryHTML(b uv.ScreenBuffer, w, h int, title string) string {
	var out strings.Builder
	out.WriteString("<!doctype html><meta charset=\"utf-8\"><title>")
	out.WriteString(html.EscapeString(title))
	out.WriteString("</title><style>body{background:#101322;color:#e4e6ed;padding:20px}pre{font-family:'DejaVu Sans Mono',monospace;font-size:13px;line-height:18px;white-space:pre;margin:0}small{color:#87999f}</style><small>Offline layout fixture · not a Ghostty capture</small><pre>")
	for y := range h {
		for x := range w {
			c := b.CellAt(x, y)
			if c == nil || c.Width == 0 {
				continue
			}
			fmt.Fprintf(&out, "<span style=\"display:inline-block;width:%dch;", c.Width)
			if fg := galleryRGB(c.Style.Fg); fg != "" {
				out.WriteString("color:")
				out.WriteString(fg)
				out.WriteByte(';')
			}
			if bg := galleryRGB(c.Style.Bg); bg != "" {
				out.WriteString("background-color:")
				out.WriteString(bg)
				out.WriteByte(';')
			}
			if c.Style.Attrs&uv.AttrBold != 0 {
				out.WriteString("font-weight:bold;")
			}
			if c.Style.Attrs&uv.AttrFaint != 0 {
				out.WriteString("opacity:0.5;")
			}
			if c.Style.Attrs&uv.AttrItalic != 0 {
				out.WriteString("font-style:italic;")
			}
			if c.Style.Attrs&(uv.AttrBlink|uv.AttrRapidBlink) != 0 {
				out.WriteString("text-decoration:blink;")
			}
			if c.Style.Attrs&uv.AttrReverse != 0 {
				out.WriteString("filter:invert(1);")
			}
			if c.Style.Attrs&uv.AttrConceal != 0 {
				out.WriteString("visibility:hidden;")
			}
			if c.Style.Attrs&uv.AttrStrikethrough != 0 {
				out.WriteString("text-decoration:line-through;")
			}
			if c.Style.Underline != uv.UnderlineNone {
				out.WriteString("text-decoration-line:underline;")
				if c.Style.Underline == uv.UnderlineDouble {
					out.WriteString("text-decoration-style:double;")
				}
				if underline := galleryRGB(c.Style.UnderlineColor); underline != "" {
					out.WriteString("text-decoration-color:" + underline + ";")
				}
			}
			out.WriteString("\">")
			s := c.Content
			if s == "" {
				s = " "
			}
			out.WriteString(html.EscapeString(s))
			out.WriteString("</span>")
		}
		out.WriteByte('\n')
	}
	out.WriteString("</pre>")
	return out.String()
}
