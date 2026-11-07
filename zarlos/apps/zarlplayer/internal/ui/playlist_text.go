package ui

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	playlistTextInputLimit  = 16 << 10
	playlistTextOutputLimit = 4 << 10
)

// playlistText converts untrusted playlist metadata to bounded display text only.
// Tokenize before entity decoding so escaped tags remain literal text.
func playlistText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) > playlistTextInputLimit {
		s = s[:playlistTextInputLimit]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	z := html.NewTokenizer(strings.NewReader(s))
	var text strings.Builder
	skip := ""
	for {
		t := z.Next()
		if t == html.ErrorToken {
			break
		}
		switch t {
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			if skip == "" && (string(name) == "script" || string(name) == "style") {
				if t == html.StartTagToken {
					skip = string(name)
				}
			}
			if skip == "" {
				text.WriteByte(' ')
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if string(name) == skip {
				skip = ""
			}
			if skip == "" {
				text.WriteByte(' ')
			}
		case html.TextToken:
			if skip == "" {
				text.Write(z.Text()) // tokenizer decodes entities exactly once
			}
		}
	}
	var out strings.Builder
	for _, word := range strings.Fields(text.String()) {
		space := 0
		if out.Len() != 0 {
			space = 1
		}
		if out.Len()+space >= playlistTextOutputLimit {
			break
		}
		if space != 0 {
			out.WriteByte(' ')
		}
		for _, r := range word {
			if out.Len()+utf8.RuneLen(r) > playlistTextOutputLimit {
				return out.String()
			}
			out.WriteRune(r)
		}
	}
	return out.String()
}
