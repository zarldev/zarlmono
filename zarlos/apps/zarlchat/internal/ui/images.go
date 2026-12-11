package ui

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

type imageCommand struct {
	id               uint32
	frame, placement string
}

// imageOutput owns only currently visible media IDs. Scrolling, overlays and
// exit release those pixels without touching other applications' images.
type imageOutput struct {
	*os.File
	mu              sync.Mutex
	desired         []imageCommand
	uploaded        map[uint32]bool
	active, invalid bool
}

func (o *imageOutput) publishImages(images []imageCommand) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.desired = append([]imageCommand(nil), images...)
}
func (o *imageOutput) invalidate() { o.mu.Lock(); defer o.mu.Unlock(); o.invalid = true }
func (o *imageOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	enter, exit := bytes.Contains(p, []byte("\x1b[?1049h")), bytes.Contains(p, []byte("\x1b[?1049l"))
	active := o.active || enter
	old := o.uploaded
	if enter {
		old = nil
	}
	next := make(map[uint32]bool, len(o.desired))
	var before, after strings.Builder
	if active {
		if exit {
			for id := range old {
				before.WriteString(termimage.Delete(id))
			}
		} else {
			for _, image := range o.desired {
				if image.id == 0 || next[image.id] {
					continue
				}
				next[image.id] = true
				if !old[image.id] || o.invalid {
					after.WriteString(image.frame)
				}
				after.WriteString(image.placement)
			}
			for id := range old {
				if !next[id] {
					after.WriteString(termimage.Delete(id))
				}
			}
		}
	}
	payload := bytes.ReplaceAll(p, []byte(ansi.SetModeSynchronizedOutput), nil)
	payload = bytes.ReplaceAll(payload, []byte(ansi.ResetModeSynchronizedOutput), nil)
	var out bytes.Buffer
	out.WriteString(ansi.SetModeSynchronizedOutput)
	out.WriteString(before.String())
	out.Write(payload)
	out.WriteString(after.String())
	out.WriteString(ansi.ResetModeSynchronizedOutput)
	n, err := o.File.Write(out.Bytes())
	if err == nil && n != out.Len() {
		err = io.ErrShortWrite
	}
	if err != nil {
		o.invalid = true
		return 0, err
	}
	o.active, o.uploaded, o.invalid = active && !exit, next, false
	return len(p), nil
}
func (o *imageOutput) WriteString(s string) (int, error) { return o.Write([]byte(s)) }

// RenderTo writes a view and its native graphics to a terminal file. Repeated
// calls retain only currently visible images; the caller owns the file and
// terminal lifecycle.
func (m *Model) RenderTo(file *os.File) error {
	if m.output == nil {
		m.output = &imageOutput{File: file}
	}
	view := m.View()
	frame := view.Content
	if !m.output.active {
		frame = "\x1b[?1049h" + frame
	}
	_, err := m.output.Write([]byte(frame))
	return err
}
