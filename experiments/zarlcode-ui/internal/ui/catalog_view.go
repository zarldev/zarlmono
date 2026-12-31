package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

type inventoryResult struct {
	previewID  capability.ID
	preview    string
	discovered bool
	profiles   []capability.Descriptor
	issues     int
}

// Inventory loads metadata except for an explicit named skill preview.
// Only one request is owned at once; a new preview supersedes pending discovery.
type inventory struct {
	inventoryResult
	nextKind           capability.Kind
	nextName           string
	pending            chan inventoryResult
	cancel             context.CancelFunc
	visible, canInsert *f.Property[bool]
	selected           capability.Descriptor
}

func (inv *inventory) refresh(root string) { inv.load(root, "", "") }
func (inv *inventory) load(root string, kind capability.Kind, name string) {
	if inv.pending != nil {
		if name != "" {
			inv.nextKind, inv.nextName = kind, name
			inv.cancel()
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	result := make(chan inventoryResult, 1)
	inv.pending, inv.cancel = result, cancel
	go func() {
		profiles, issues := session.DiscoverProfiles(ctx, root)
		loaded := inventoryResult{profiles: profiles, issues: issues, discovered: true}
		if kind == capability.KindSkill {
			body, err := session.SkillPreview(ctx, root, name)
			if err != nil {
				loaded.issues++
			} else {
				loaded.previewID = capability.ID("profile.skill." + name)
				loaded.preview = body
			}
		}
		if ctx.Err() != nil {
			loaded.issues++
		}
		cancel()
		result <- loaded
	}()
}

func (inv *inventory) close() {
	if inv.pending != nil {
		inv.cancel()
		<-inv.pending
		inv.pending, inv.cancel = nil, nil
	}
}

func (c *chats) pollInventory() bool {
	inv := &c.inspector.inventory
	select {
	case result := <-inv.pending:
		inv.pending, inv.cancel = nil, nil
		if inv.nextName != "" {
			kind, name := inv.nextKind, inv.nextName
			inv.nextKind, inv.nextName = "", ""
			inv.load(c.launch.Root, kind, name)
			return true
		}
		inv.inventoryResult = result
		c.slashSuggestions.inventoryChanged = true
		if c.items[c.current].tab == InspectorTabs.CATALOG {
			c.syncInspector()
		}
		return true
	default:
		return false
	}
}

func (c *chats) openCatalog(kind capability.Kind) {
	s := &c.items[c.current]
	s.requestedProfile = ""
	s.catalogKind = kind
	s.capabilityID = ""
	c.inspectTab(InspectorTabs.CATALOG)
}

func (c *chats) inventoryControls() f.Element {
	inv := &c.inspector.inventory
	inv.visible = f.NewProperty(false)
	inv.canInsert = f.NewProperty(false)
	filter := func(kind capability.Kind, title string) f.Element {
		label := title
		if kind == capability.KindAgent {
			label = "profiles"
		}
		return f.Button(label).ID("catalog-"+title).Small().Variant(f.Ghost).Padding(spaceXS, spaceXS).OnClick(func() {
			s := &c.items[c.current]
			s.requestedProfile = ""
			s.catalogKind = kind
			s.capabilityID = ""
			c.syncInspector()
		})
	}
	return f.FlexRow(filter("", "all"), filter(capability.KindSkill, "skills"), filter(capability.KindAgent, "agents"), filter(capability.KindTool, "tools"), space(),
		f.Button("use in draft").ID("catalog-insert").Small().Variant(f.Outline).BindVisible(inv.canInsert).OnClick(func() {
			item := inv.selected
			c.appendDraft(profileDraft(item))
		}),
	).BindVisible(inv.visible).Align(f.AlignCenter).NoShrink()
}

func (c *chats) catalogDetail(rows *detailRows) (string, int) {
	d := &c.inspector.directory
	inv := &d.inventory
	s := &c.items[c.current]
	// Only definitions come from the profile loader. Runtime runs are not
	// capabilities, even if the display name matches an installed profile.
	d.capabilities = append(d.capabilities[:0], inv.profiles...)
	d.capabilities = append(d.capabilities, s.thread.ObservedCapabilities()...)
	for _, action := range c.commandRegistry.Snapshot() {
		d.capabilities = append(d.capabilities, capability.Descriptor{ID: capability.ID("command." + string(action.ID)), Kind: capability.KindCommand, Title: action.Title, Source: "Desktop", Description: strings.TrimSpace(action.Slash + "  " + cmp.Or(action.Shortcut, "No shortcut assigned"))})
	}
	if s.catalogKind != "" {
		d.capabilities = slices.DeleteFunc(d.capabilities, func(item capability.Descriptor) bool { return item.Kind != s.catalogKind })
	}
	if platform := c.launch.Platform; platform != nil {
		slices.SortStableFunc(d.capabilities, func(a, b capability.Descriptor) int {
			return platform.Config.CompareOrder(string(a.ID), string(b.ID))
		})
	}
	selected := -1
	for index, item := range d.capabilities {
		if item.ID == s.capabilityID || index == 0 {
			selected = index
		}
		name := item.Title
		if c.launch.Platform != nil {
			name = cmp.Or(c.launch.Platform.Config.Labels[string(item.ID)], name)
		}
		kind := string(item.Kind)
		if item.Kind == capability.KindAgent {
			kind = "profile"
		}
		d.labels = append(d.labels, kind+"  ·  "+name)
	}
	heading := fmt.Sprintf("Catalog · %s · %d", cmp.Or(string(s.catalogKind), "all"), len(d.labels))
	if s.catalogKind == capability.KindAgent {
		heading = fmt.Sprintf("Agent profiles  ·  %d", len(d.labels))
	}
	if inv.pending != nil {
		heading += " · loading…"
	} else if inv.issues != 0 {
		heading += fmt.Sprintf(" · %d issues", inv.issues)
	}
	inv.canInsert.Set(false)
	if s.requestedProfile != "" && (inv.pending != nil || selected < 0 || d.capabilities[selected].ID != s.requestedProfile) {
		if inv.pending != nil {
			rows.plain("Looking up profile…")
		} else {
			rows.plain("No matching profile. Select a name from the list or type /skill or /agent to browse.")
		}
		return heading, -1
	}
	if selected < 0 {
		if inv.pending == nil {
			rows.plain("No matching profiles or observations. Reopen Catalog to refresh.")
		}
		return heading, selected
	}
	item := d.capabilities[selected]
	s.capabilityID = item.ID
	inv.selected = item
	profile := item.Kind == capability.KindSkill || item.Kind == capability.KindAgent
	inv.canInsert.Set(profile)
	rows.title(item.Title)
	rows.plain(string(item.ID))
	if item.Kind == capability.KindAgent {
		rows.profileSettings(item.Agent)
	} else {
		rows.plain("Source: " + item.Source)
	}
	if item.Permission != "" {
		rows.plain("Access: " + item.Permission)
	}
	if item.Kind == capability.KindCommand {
		rows.plain(item.Description)
	} else {
		rows.markdown(item.Description)
	}
	if profile {
		rows.plain("Use in draft requests this profile by name. No instructions are submitted automatically.")
		if item.ID == inv.previewID && inv.preview != "" {
			rows.title("Local skill preview · not sent")
			rows.markdown(inv.preview)
		}
	}
	return heading, selected
}

func (rows *detailRows) profileSettings(a capability.AgentProfile) {
	const inherited = "Inherited"
	rows.title("Profile settings")
	rows.plain("Provider: " + cmp.Or(a.Provider, inherited))
	rows.plain("Model: " + cmp.Or(a.Model, inherited))
	rows.plain("Mode: " + cmp.Or(a.Mode, inherited))
	limit := inherited
	if a.MaxIterations > 0 {
		limit = fmt.Sprint(a.MaxIterations)
	}
	rows.plain("Max iterations: " + limit)
	// The released loader does not distinguish omitted thinking from false.
	if a.ThinkingRequested {
		rows.plain("Thinking: requested")
	} else {
		rows.plain("Thinking: not requested")
	}
	rows.plain("Tool output: " + cmp.Or(a.ToolOutputFormat, inherited))
	rows.plain("Tool access: set by the harness")
	if a.WorkspaceDeclared {
		rows.add("Workspace override not enforced. Child runs use the parent workspace.", amber, false)
	}
}

func (c *chats) appendDraft(text string) {
	u := c.inspector.ui
	u.Blur()
	draft := c.draft.Get()
	if draft != "" {
		draft += "\n\n"
	}
	c.draft.Set(draft + text)
	if c.inspector.narrow {
		c.showInspector(false)
	}
	c.focusDraftEnd(u)
}
