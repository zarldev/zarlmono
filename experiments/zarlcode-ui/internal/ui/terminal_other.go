//go:build !linux || !cgo || !ghostty

package ui

import f "github.com/wailsapp/wails/v3/pkg/fluidui"

// Non-Ghostty builds keep all harness features and omit only the local PTY.
type terminalDock struct{}

func (*terminalDock) remove(int) error                    { return nil }
func (*terminalDock) close()                              {}
func (*terminalDock) active() bool                        { return false }
func (*terminalDock) poll(*f.UI) bool                     { return false }
func (*chats) terminalButton(*f.UI) f.Element             { return f.FlexRow().Width(f.Px(0)) }
func (*terminalDock) show(bool)                           {}
func (*chats) terminalPane(*f.UI) f.Element               { return f.FlexRow().Height(f.Px(0)) }
func (*chats) terminalKey(*f.UI, f.Key, f.Modifiers) bool { return false }
func (*chats) switchTerminal()                            {}
func (*chats) terminalInUse(int) bool                     { return false }
