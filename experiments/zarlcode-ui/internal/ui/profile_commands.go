package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
)

func (c *chats) beginProfileChoice(u *f.UI, prefix string) {
	if c.draft.Get() != "" {
		// A palette action must not replace text already being composed.
		kind, _ := namedPrefix(prefix + " ")
		c.openCatalog(kind)
		return
	}
	u.Blur()
	c.draft.Set(prefix + " ")
	if c.inspector.narrow {
		c.showInspector(false)
	}
	c.focusDraftEnd(u)
}

func (c *chats) focusDraftEnd(u *f.UI) {
	session := c.current
	u.Post(func() {
		if c.current != session || !u.Visible("draft") {
			return
		}
		u.FocusWidget("draft")
		n := utf8.RuneCountInString(c.draft.Get())
		if err := u.SetSelection("draft", n, n); err != nil {
			u.Announce("Draft updated")
		}
	})
}

func namedPrefix(text string) (capability.Kind, string) {
	switch {
	case strings.HasPrefix(text, "/skill "):
		return capability.KindSkill, "/skill "
	case strings.HasPrefix(text, "/agent "):
		return capability.KindAgent, "/agent "
	default:
		return "", ""
	}
}

// A skill can have a direct slash alias only if it fits in a single token.
// Native commands, user prompts and extension commands always keep their names.
func (c *chats) skillSlash(p capability.Descriptor) string {
	if p.Kind != capability.KindSkill || strings.ContainsAny(p.Title, " /\\\t\r\n…") || p.Title == "name" {
		return ""
	}
	slash := "/" + p.Title
	for _, action := range c.actions {
		if action.Slash == slash {
			return ""
		}
	}
	return slash
}

func (c *chats) skillBySlash(slash string) (capability.Descriptor, bool) {
	if name, ok := strings.CutPrefix(slash, "/"); ok && name != "" {
		for _, p := range c.inspector.inventory.profiles {
			if p.Title == name && c.skillSlash(p) == slash {
				return p, true
			}
		}
	}
	return capability.Descriptor{}, false
}

// Dynamic suggestions come from the same safe metadata as Catalog. No profile
// body or workspace hook is run as a result of editing a draft.
func (c *chats) profileSuggestions(text string) []command.Descriptor {
	kind, prefix := namedPrefix(text)
	if !strings.HasPrefix(text, "/") {
		return nil
	}
	if kind == "" {
		kind, prefix = capability.KindSkill, "/"
	}
	inv := &c.inspector.inventory
	if !inv.discovered && inv.pending == nil {
		inv.refresh(c.launch.Root)
	}
	filter := strings.TrimPrefix(text, prefix)
	var matches []command.Descriptor
	for _, p := range inv.profiles {
		if p.Kind != kind || !strings.HasPrefix(p.Title, filter) {
			continue
		}
		if prefix == "/" && c.skillSlash(p) == "" {
			continue
		}
		matches = append(matches, command.Descriptor{ID: command.ID(p.ID), Slash: prefix + p.Title, Title: p.Description})
	}
	return matches
}

func (c *chats) profileCommand(u *f.UI, text string) bool {
	kind, prefix := namedPrefix(text)
	if kind == "" {
		skill, ok := c.skillBySlash(text)
		if !ok {
			return false
		}
		u.Blur()
		c.draft.Set(profileDraft(skill))
		c.focusDraftEnd(u)
		return true
	}
	name := strings.TrimSpace(strings.TrimPrefix(text, prefix))
	// Reserve only the named command syntax, not arbitrary paths or prose.
	if name == "" || strings.ContainsAny(name, "/\\\r\n") {
		return false
	}
	s := &c.items[c.current]
	u.Blur()
	c.draft.Set("")
	s.catalogKind = kind
	s.capabilityID = capability.ID("profile." + string(kind) + "." + name)
	s.requestedProfile = s.capabilityID
	inv := &c.inspector.inventory
	inv.previewID, inv.preview = "", ""
	inv.load(c.launch.Root, kind, name)
	c.inspectTab(InspectorTabs.CATALOG)
	return true
}

func profileDraft(item capability.Descriptor) string {
	if item.Kind == capability.KindSkill {
		return fmt.Sprintf("Load the skill named %q with skill_load and use it for the following task: ", item.Title)
	}
	return fmt.Sprintf("Use the agent named %q for the following task: ", item.Title)
}
