package ui

import (
	"os"

	"github.com/charmbracelet/x/term"
)

// terminalOutput borrows the actual terminal file while serializing rendered
// writes through GraphicsOutput. Bubble Tea needs the full terminal-file method
// set (Read, Write, Close and Fd), not only io.Writer, to discover screen bounds.
type terminalOutput struct {
	*os.File
	graphics *GraphicsOutput
}

var _ term.File = (*terminalOutput)(nil)

func (o *terminalOutput) Write(p []byte) (int, error) { return o.graphics.Write(p) }
func (o *terminalOutput) WriteString(text string) (int, error) {
	return o.graphics.WriteString(text)
}
