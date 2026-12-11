package ui_test

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func TestInlineMediaAndSuppliedLogo(t *testing.T) {
	backend := chat.NewDemo()
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	rendered := plain(m)
	logo, err := os.ReadFile("logo.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rendered, strings.Split(string(logo), "\n")[0]) {
		t.Fatal("supplied header wordmark missing")
	}
	if !strings.Contains(m.View().Content, "▀") || !strings.Contains(rendered, "The same photo") {
		t.Fatal("photos not inline")
	}
	key(m, 'j', "j")
	key(m, tea.KeyTab, "")
	rendered = plain(m)
	if !strings.Contains(rendered, "video · 0:12") || strings.Contains(rendered, "Video · open on phone") || !strings.Contains(m.View().Content, "▀") {
		t.Fatal("video thumbnail unavailable")
	}
	for _, size := range [][2]int{{76, 18}, {100, 30}, {140, 44}, {40, 14}, {28, 10}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, line := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatal("media overflow")
			}
		}
	}
}
func TestEmbeddedPreviewsDoNotDownloadAndRevokesClearThem(t *testing.T) {
	backend := chat.NewDemo()
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	if !strings.Contains(m.View().Content, "▀") {
		t.Fatal("inline preview absent")
	}
	backend.Remove("demo:alex", "2")
	backend.Remove("demo:alex", "8")
	// Refresh through a completed local send command, without timers or providers.
	key(m, tea.KeyEnter, "")
	text(m, "hello")
	cmd := key(m, tea.KeyEnter, "")
	if cmd == nil {
		t.Fatal("send command")
	}
	m.Update(cmd())
	if strings.Contains(plain(m), "photo · i enlarge") {
		t.Fatal("revoked thumbnail remains visible")
	}
}

type gallerySendFailure struct{ chat.Backend }

func (gallerySendFailure) Send(context.Context, string, string) error {
	return errors.New("offline fixture: synthetic send failure")
}

func TestVisualGallery(t *testing.T) {
	dir := os.Getenv("ZARLCHAT_UI_GALLERY")
	if dir == "" {
		t.Skip("set ZARLCHAT_UI_GALLERY for offline visual fixtures")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	palette := os.Getenv("ZARL_FAMILY_GALLERY_THEME")
	if palette != "" {
		if _, ok := theme.ByName(palette); !ok {
			t.Fatalf("unknown gallery theme %q", palette)
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}, {140, 44}, {60, 22}} {
		for _, scene := range []string{"photos", "video", "composer", "composer-unfocused", "theme", "help", "error"} {
			backend := chat.Backend(chat.NewDemo())
			if scene == "error" {
				backend = gallerySendFailure{backend}
			}
			m := ui.New(t.Context(), backend, ui.Options{Demo: true, Theme: palette})
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			switch scene {
			case "video":
				key(m, 'j', "j")
			case "composer", "composer-unfocused", "error":
				key(m, tea.KeyEnter, "")
				text(m, "offline draft")
				if scene == "composer-unfocused" {
					key(m, tea.KeyEsc, "")
				}
				if scene == "error" {
					cmd := key(m, tea.KeyEnter, "")
					if cmd == nil {
						t.Fatal("synthetic send command missing")
					}
					m.Update(cmd()) // Execute only the local fake, never a provider send.
					if size[0] >= 80 && !strings.Contains(plain(m), "synthetic send failure") {
						t.Fatalf("error footer missing: %q", plain(m))
					}
				}
			case "theme":
				m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
				if !strings.Contains(plain(m), "theme appearance") {
					t.Fatal("theme picker missing")
				}
			case "help":
				key(m, '?', "?")
			}
			// Compact view requires timeline focus to display media; never Tab
			// through composer, help or error as that would alter their fixtures.
			if size[0] < 76 && (scene == "photos" || scene == "video") {
				key(m, tea.KeyTab, "")
			}
			for _, line := range strings.Split(m.View().Content, "\n") {
				if ansi.StringWidth(line) > size[0] {
					t.Fatalf("%s %dx%d: row overflow", scene, size[0], size[1])
				}
			}
			title := fmt.Sprintf("%s-%dx%d", scene, size[0], size[1])
			body := styledHTML(m.View().Content)
			page := "<!doctype html><meta charset=utf-8><title>" + title + "</title><style>body{background:#101322;color:#e4e6ed;padding:20px}pre{font-family:'DejaVu Sans Mono',monospace;font-size:13px;line-height:18px;white-space:pre}small{color:#87999f}</style><small>Offline layout fixture · not a Ghostty capture</small><pre>" + body + "</pre>"
			if err := os.WriteFile(filepath.Join(dir, title+".html"), []byte(page), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

var sgr = regexp.MustCompile(`\x1b\[([0-9;]*)m`)

func styledHTML(text string) string {
	var b strings.Builder
	fg, bg := "", ""
	bold, dim, italic, underline, reverse, strike := false, false, false, false, false, false
	write := func(s string) {
		if s == "" {
			return
		}
		style := ""
		if fg != "" {
			style += "color:" + fg + ";"
		}
		if bg != "" {
			style += "background-color:" + bg + ";"
		}
		if bold {
			style += "font-weight:bold;"
		}
		if dim {
			style += "opacity:0.5;"
		}
		if italic {
			style += "font-style:italic;"
		}
		if underline {
			style += "text-decoration:underline;"
		}
		if strike {
			style += "text-decoration:line-through;"
		}
		if reverse {
			style += "filter:invert(1);"
		}
		b.WriteString("<span style=\"" + style + "\">" + html.EscapeString(s) + "</span>")
	}
	pos := 0
	for _, match := range sgr.FindAllStringSubmatchIndex(text, -1) {
		write(text[pos:match[0]])
		codes := strings.Split(text[match[2]:match[3]], ";")
		for i := 0; i < len(codes); i++ {
			switch codes[i] {
			case "0", "":
				fg, bg = "", ""
				bold, dim, italic, underline, reverse, strike = false, false, false, false, false, false
			case "1":
				bold = true
			case "2":
				dim = true
			case "3":
				italic = true
			case "4":
				underline = true
			case "7":
				reverse = true
			case "9":
				strike = true
			case "22":
				bold, dim = false, false
			case "23":
				italic = false
			case "24":
				underline = false
			case "27":
				reverse = false
			case "29":
				strike = false
			case "39":
				fg = ""
			case "49":
				bg = ""
			case "38", "48":
				if i+4 < len(codes) && codes[i+1] == "2" {
					r, _ := strconv.Atoi(codes[i+2])
					g, _ := strconv.Atoi(codes[i+3])
					blue, _ := strconv.Atoi(codes[i+4])
					c := fmt.Sprintf("#%02x%02x%02x", r, g, blue)
					if codes[i] == "38" {
						fg = c
					} else {
						bg = c
					}
					i += 4
				}
			}
		}
		pos = match[1]
	}
	write(text[pos:])
	return b.String()
}
