package session

import (
	"fmt"
	"strings"

	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// ProcessTail is the selected view's independent cursor into the existing
// process manager. It never consumes the harness's own bash_output cursor.
type ProcessTail struct {
	id       string
	out, err uint64
	text     string
	status   string
	finished bool
}

// Read updates a bounded display tail and reports whether another poll is needed.
func (p *ProcessTail) Read(t *Thread, id string) (string, string, bool) {
	if p.id != id {
		*p = ProcessTail{id: id}
	}
	if p.finished {
		return p.text, p.status, false
	}
	s, err := t.host.processes.Output(code.ProcessID(id), p.out, p.err, 128)
	if err != nil {
		p.finished = true
		p.status = "process unavailable"
		return p.text, p.status, false
	}
	p.out, p.err = s.StdoutCursor, s.StderrCursor
	var b strings.Builder
	if n := s.StdoutDroppedSince + s.StderrDroppedSince; n > 0 {
		fmt.Fprintf(&b, "[%d lines dropped]\n", n)
	}
	for _, line := range s.Stdout {
		fmt.Fprintln(&b, line)
	}
	for _, line := range s.Stderr {
		fmt.Fprintln(&b, "stderr  "+line)
	}
	if b.Len() > 0 {
		p.text += displayText(b.String())
		if len(p.text) > 64<<10 {
			p.text = "[earlier lines omitted]\n" + strings.ToValidUTF8(p.text[len(p.text)-(60<<10):], "�")
		}
	}
	p.status = "running"
	if s.ExitCode != nil && len(s.Stdout) < 128 && len(s.Stderr) < 128 {
		p.finished = true
		p.status = fmt.Sprintf("exit %d", *s.ExitCode)
	}
	return p.text, p.status, !p.finished
}
