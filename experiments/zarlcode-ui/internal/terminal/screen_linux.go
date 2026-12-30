//go:build linux && cgo && ghostty

// Package terminal presents an ordered, user-owned PTY stream. It has no
// access to the model, tool dispatcher, session database or agent input.
package terminal

/*
#cgo CFLAGS: -I${SRCDIR}/../../../../build/desktop/ghostty-1.4.0/include
#cgo LDFLAGS: -l:libghostty-vt.so.0
#include <ghostty/vt/terminal.h>
#include <ghostty/vt/formatter.h>

// Use the active screen, including alternate-screen transitions. Keep the
// reference renderer's text projection bounded independently of PTY traffic.
static GhosttyResult format_screen(GhosttyTerminal vt, uint8_t* dst, size_t cap, size_t* len) {
    GhosttyFormatterTerminalOptions options = GHOSTTY_INIT_SIZED(GhosttyFormatterTerminalOptions);
    options.extra = GHOSTTY_INIT_SIZED(GhosttyFormatterTerminalExtra);
    options.extra.screen = GHOSTTY_INIT_SIZED(GhosttyFormatterScreenExtra);
    options.emit = GHOSTTY_FORMATTER_FORMAT_PLAIN;
    options.trim = true;
    GhosttyFormatter formatter;
    GhosttyResult result = ghostty_formatter_terminal_new(NULL, &formatter, vt, options);
    if (result != GHOSTTY_SUCCESS) return result;
    result = ghostty_formatter_format_buf(formatter, dst, cap, len);
    ghostty_formatter_free(formatter);
    return result;
}
static GhosttyResult limit_history(GhosttyTerminal vt) {
    size_t lines = 256;
    return ghostty_terminal_set(vt, GHOSTTY_TERMINAL_OPT_SCROLLBACK_MAX_LINES, &lines);
}
*/
import "C"

import (
	"fmt"
	"strings"
	"unsafe"
)

type screen struct {
	vt  C.GhosttyTerminal
	buf []byte
}

func newScreen(cols, rows uint16) (*screen, error) {
	s := &screen{buf: make([]byte, 256<<10)}
	if code := C.ghostty_terminal_new(nil, &s.vt, C.uint16_t(cols), C.uint16_t(rows)); code != 0 {
		return nil, fmt.Errorf("create Ghostty screen: %d", code)
	}
	if code := C.limit_history(s.vt); code != 0 {
		s.close()
		return nil, fmt.Errorf("configure Ghostty history: %d", code)
	}
	return s, nil
}
func (s *screen) close() { C.ghostty_terminal_free(s.vt) }
func (s *screen) resize(cols, rows uint16) error {
	if code := C.ghostty_terminal_resize(s.vt, C.uint16_t(cols), C.uint16_t(rows), 9, 19); code != 0 {
		return fmt.Errorf("resize Ghostty: %d", code)
	}
	return nil
}
func (s *screen) feed(data []byte) {
	if len(data) > 0 {
		C.ghostty_terminal_vt_write(s.vt, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.size_t(len(data)))
	}
}
func (s *screen) text(rows int) string {
	var size C.size_t
	if C.format_screen(s.vt, (*C.uint8_t)(unsafe.Pointer(&s.buf[0])), C.size_t(len(s.buf)), &size) != 0 {
		return "[terminal display limit reached]"
	}
	text := string(s.buf[:int(size)])
	end := len(text)
	for range rows {
		at := strings.LastIndexByte(text[:end], '\n')
		if at < 0 {
			return text
		}
		end = at
	}
	return text[end+1:]
}
