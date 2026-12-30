package ui

import (
	"fmt"
	"image/color"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	ext "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// Native rows share the conversation viewport. These are display spans, not
// terminal escapes, HTML, or a separate scroll surface for every response.
type runStyle struct {
	color  color.NRGBA
	weight int
	size   float64
	chip   bool
}
type span struct {
	runStyle
	text string
}
type prose struct {
	src         []byte
	width, used int
	lines       []line
	row         line
	indent      string
	quote       int
}

var markdownParser = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()

func markdownRows(src string, columns int) []line {
	p := prose{src: []byte(src), width: max(12, columns)}
	root := markdownParser.Parse(text.NewReader(p.src))
	p.children(root, runStyle{color: ink, weight: 400, size: 15})
	p.flush()
	return p.lines
}
func (p *prose) flush() {
	if len(p.row.spans) > 0 {
		p.lines = append(p.lines, p.row)
	}
	p.row = line{}
	p.used = 0
}
func (p *prose) appendPart(value string, style runStyle) {
	if value == "" {
		return
	}
	p.row.text += value
	runs := p.row.spans
	if len(runs) > 0 && runs[len(runs)-1].runStyle == style {
		runs[len(runs)-1].text += value
	} else {
		p.row.spans = append(runs, span{style, value})
	}
	p.used += ansi.StringWidth(value)
}
func (p *prose) add(value string, style runStyle) {
	for token := range strings.SplitAfterSeq(value, " ") {
		for chunk := range strings.SplitAfterSeq(token, "\n") {
			word := strings.TrimSuffix(chunk, "\n")
			// Most streamed tokens fit the current row. Append once instead of
			// copying the text and its styled span for every grapheme. Keep the
			// existing grapheme walk for wraps, indentation and line breaks.
			if chunk == word && (p.used > 0 || p.row.code) && len(word) <= p.width-p.used {
				p.appendPart(word, style)
				continue
			}
			if !p.row.code && p.used > 0 && p.used+ansi.StringWidth(strings.TrimRight(word, " ")) > p.width {
				p.flush()
				p.row.soft = true
			}
			g := uniseg.NewGraphemes(word)
			for g.Next() {
				if p.used+g.Width() > p.width {
					code := p.row.code
					p.flush()
					p.row.soft = true
					p.row.code = code
				}
				if p.used == 0 && !p.row.code {
					if g.Str() == " " && !p.row.soft {
						continue
					}
					if !p.row.soft {
						p.appendPart(p.indent+strings.Repeat("│ ", p.quote), runStyle{color: steel, weight: 400, size: 14})
					}
				}
				p.appendPart(g.Str(), style)
			}
			if chunk != word {
				if len(p.row.spans) == 0 {
					p.appendPart(" ", style)
				}
				code := p.row.code
				p.flush()
				p.row.code = code
			}
		}
	}
}
func (p *prose) children(node ast.Node, style runStyle) {
	for n := node.FirstChild(); n != nil; n = n.NextSibling() {
		p.walk(n, style)
	}
}
func (p *prose) walk(n ast.Node, s runStyle) {
	switch v := n.(type) {
	case *ast.Heading:
		p.flush()
		s.weight = 700
		s.size = 17
		s.color = steel
		if v.Level == 1 {
			s.size = 19
		}
		p.children(n, s)
		p.flush()
	case *ast.Paragraph, *ast.TextBlock:
		p.children(n, s)
		p.flush()
		if _, ok := n.(*ast.Paragraph); ok && n.NextSibling() != nil {
			p.lines = append(p.lines, line{})
		}
	case *ast.Text:
		p.add(string(v.Segment.Value(p.src)), s)
		if v.HardLineBreak() {
			p.flush()
		} else if v.SoftLineBreak() {
			p.add(" ", s)
		}
	case *ast.String:
		p.add(string(v.Value), s)
	case *ast.Emphasis:
		if v.Level == 2 {
			s.weight = 700
			s.color = steel
		} else {
			s.color = mauve
		}
		p.children(n, s)
	case *ast.CodeSpan:
		s.chip = true
		s.color = amber
		s.size = 14
		p.children(n, s)
	case *ast.Link, *ast.Image:
		s.color = steel
		s.weight = 600
		p.children(n, s)
	case *ast.AutoLink:
		s.color = steel
		p.add(string(v.Label(p.src)), s)
	case *ast.Blockquote:
		p.flush()
		p.quote++
		s.color = muted
		p.children(n, s)
		p.flush()
		p.quote--
	case *ast.List:
		p.flush()
		idx := v.Start
		for item := n.FirstChild(); item != nil; item = item.NextSibling() {
			marker := "•  "
			if v.IsOrdered() {
				marker = fmt.Sprintf("%d. ", idx)
				idx++
			}
			old := p.indent
			p.add(marker, runStyle{color: steel, size: 14, weight: 600})
			p.indent += strings.Repeat(" ", ansi.StringWidth(marker))
			p.children(item, s)
			p.flush()
			p.indent = old
		}
	case *ext.TaskCheckBox:
		if v.IsChecked {
			s.color = sage
			p.add("✓ ", s)
		} else {
			p.add("□ ", s)
		}
	case *ext.Strikethrough:
		s.color = muted
		p.children(n, s)
	case *ext.TableHeader, *ext.TableRow:
		p.flush()
		if _, ok := n.(*ext.TableHeader); ok {
			s.color = steel
			s.weight = 700
		}
		for cell := n.FirstChild(); cell != nil; cell = cell.NextSibling() {
			if cell != n.FirstChild() {
				p.add("  │  ", runStyle{color: guide, size: 14, weight: 400})
			}
			p.children(cell, s)
		}
		p.flush()
	case *ast.ThematicBreak:
		p.flush()
		p.lines = append(p.lines, line{heading: true})
	case *ast.FencedCodeBlock:
		p.code(string(v.Language(p.src)), string(v.Lines().Value(p.src)))
	case *ast.CodeBlock:
		p.code("", string(v.Lines().Value(p.src)))
	case *ast.RawHTML, *ast.HTMLBlock: // Never execute markup or fetch embedded media.
	default:
		p.children(n, s)
	}
}
func (p *prose) code(language, body string) {
	p.flush()
	if language == "" {
		language = "text"
	}
	p.lines = append(p.lines, line{text: ansi.Truncate(language, p.width-7, "…"), code: true, heading: true, copyText: body, tint: steel})
	p.row.code = true
	style := runStyle{color: ink, weight: 400, size: 14}
	lexer := lexers.Get(language)
	if lexer != nil && len(body) < 64<<10 {
		if next, err := lexer.Tokenise(nil, body); err == nil {
			for token := next(); token != chroma.EOF; token = next() {
				style.color = ink
				switch {
				case token.Type.InCategory(chroma.Keyword):
					style.color = mauve
				case token.Type.InCategory(chroma.Comment):
					style.color = muted
				case token.Type.InSubCategory(chroma.LiteralString):
					style.color = sage
				case token.Type.InSubCategory(chroma.LiteralNumber):
					style.color = amber
				case token.Type == chroma.NameFunction:
					style.color = steel
				}
				p.add(token.Value, style)
			}
			p.flush()
			return
		}
	}
	p.add(body, style)
	p.flush()
}
func paintSpans(r *f.Renderer, b f.Rect, runs []span) {
	for _, run := range runs {
		if b.W <= 0 {
			return
		}
		w, _ := r.Measure(run.text, run.size, run.weight)
		if run.chip {
			r.Fill(f.Rect{X: b.X, Y: b.Y + 2, W: min(w, b.W), H: b.H - 4}, 2, graphite)
		}
		r.Text(b, run.text, run.size, run.weight, run.color, false)
		b.X += w
		b.W -= w
	}
}
