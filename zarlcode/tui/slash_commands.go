package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/prompts"
)

type slashCommand struct {
	name string
	desc string
}

var slashCommands = []slashCommand{
	{name: "/clear", desc: "clear the conversation"},
	{name: "/help", desc: "open key help"},
	{name: "/init", desc: "update AGENTS.md"},
	{name: "/export", desc: "export Markdown"},
	{name: "/name", desc: "name session"},
	{name: "/reload", desc: "refresh"},
	{name: "/swarm", desc: "run a goal"},
}

func slashStatusHint(input string) string {
	input = strings.TrimSpace(input)
	if !strings.HasPrefix(input, "/") {
		return ""
	}
	var parts []string
	for _, c := range slashCommands {
		if strings.HasPrefix(c.name, input) || input == "/" {
			parts = append(parts, c.name+" "+c.desc)
		}
	}
	if len(parts) == 0 {
		return " slash command not found  ·  enter to dismiss"
	}
	return " slash commands  ·  " + strings.Join(parts, " · ")
}

func isReloadCommand(text string) bool {
	fields := strings.Fields(text)
	return len(fields) != 0 && fields[0] == "/reload"
}

func (m *UI) handleSlashSubmit(text string) tea.Cmd {
	name := strings.Fields(text)
	if len(name) == 0 || !strings.HasPrefix(name[0], "/") {
		return nil
	}
	switch name[0] {
	case "/reload":
		if len(name) != 1 {
			m.session.SetErrorToast("usage: /reload")
			return m.toastExpiryCmd()
		}
		return m.reloadDiscovery()
	case "/clear":
		return m.clearContextAndTimeline()
	case "/help":
		m.overlay.push(m.newHelpDialog())
		return nil
	case "/name":
		label := strings.TrimSpace(strings.TrimPrefix(text, name[0]))
		if label == "" {
			m.openSessionNameDialog()
			return nil
		}
		return m.setSessionLabel(label)
	case "/export":
		path := strings.TrimSpace(strings.TrimPrefix(text, name[0]))
		return m.exportSession(path)
	case "/init":
		if m.runFn != nil {
			return m.runFn(prompts.Init)
		}
		m.session.SetErrorToast("session not ready — run a turn first")
		return m.toastExpiryCmd()
	case "/swarm":
		assignment := strings.TrimSpace(strings.TrimPrefix(text, name[0]))
		return m.StartSwarm(assignment)
	default:
		m.session.SetErrorToast("unknown slash command: " + name[0])
		return m.toastExpiryCmd()
	}
}
