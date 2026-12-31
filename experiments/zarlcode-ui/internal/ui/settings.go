package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/preferences"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

// Connections and routing are deliberately separate: inspecting a backend
// must not make it the target of the next turn.
var sections = []struct {
	key, title, description string
	icon                    lucide.Icon
}{
	{"providers", "Providers", "Choose a provider for new sessions. No connections are opened here.", lucide.Plug},
	{"models & routing", "Models & routing", "Set the default model and optional Plan and Build overrides.", lucide.Cpu},
	{"response", "Response", "Adjust reasoning, detail and speed for supported models.", lucide.SlidersHorizontal},
	{"context & limits", "Context & limits", "Set token reserves, compaction and turn limits.", lucide.Gauge},
	{"agents", "Agents", "Set delegation limits and defaults for each task type.", lucide.Users},
	{"tools & processes", "Tools & processes", "Control tool output, execution and background jobs.", lucide.Terminal},
	{"guardrails", "Guardrails", "Manage checks for edits, tests and shell commands.", lucide.Shield},
	{"web & browser", "Web & browser", "Control search, browser visibility and computer tools.", lucide.Globe},
	{"mcp servers", "MCP servers", "Review registered servers and tool access.", lucide.Network},
	{"desktop", "Desktop", "UI scale and startup preferences take effect immediately.", lucide.Monitor},
	{"diagnostics & updates", "Diagnostics & updates", "Manage tracing, profiling and terminal updates.", lucide.Wrench},
}

type settingsView struct {
	shown, wide, narrow, dirty                 *f.Property[bool]
	query, section, title, description, notice *f.Property[string]
	workspace, reviewLabel                     *f.Property[string]
	root                                       string
	reviewing                                  bool
	beforeReviewQuery                          string
	beforeReviewY                              float64
	editor                                     preferences.Editor
	migration                                  migration
	fromStart                                  bool
	focus                                      string
	contentHeight                              float64
}

func newSettingsView() settingsView {
	return settingsView{
		shown: f.NewProperty(false), wide: f.NewProperty(true), narrow: f.NewProperty(false), dirty: f.NewProperty(false),
		query: f.NewProperty(""), section: f.NewProperty(sections[0].key), title: f.NewProperty(""),
		description: f.NewProperty(""), notice: f.NewProperty(""), workspace: f.NewProperty(""), reviewLabel: f.NewProperty(""),
	}
}

func (c *chats) settingsButton(u *f.UI, id string) f.Element {
	return iconAction(id, "Settings · Ctrl+,", lucide.Settings, func() { c.showSettings(u) })
}

func (c *chats) showSettings(u *f.UI) {
	p := &c.settings
	if p.shown.Get() || c.startPage.result != nil || c.tray.editing.Get() {
		return
	}
	p.fromStart = c.startPage.shown.Get()
	p.focus = u.Focused()
	u.Blur()
	c.startPage.shown.Set(false)
	c.startPage.work.Set(false)
	p.shown.Set(true)
	if p.editor.Dirty() == 0 {
		if c.launch.Store == nil {
			p.notice.Set("no settings store in this temporary window")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		editor, err := preferences.Open(ctx, c.launch.Store, c.launch.Root)
		if err != nil {
			p.notice.Set("settings unavailable · close and try again")
			return
		}
		editor.Scope = prefs.ScopeWorkspace
		p.editor, p.root = editor, c.launch.Root
		p.notice.Set("Applies to new sessions")
	} else if p.root != c.launch.Root {
		// Never relabel edits made against a different workspace as local.
		p.notice.Set("Unsaved changes for " + filepath.Base(p.root))
	}
	c.drawSettings(u, true)
	u.Post(func() { u.FocusWidget("settings-search") })
}

func (c *chats) leaveSettings(u *f.UI) {
	if c.settings.migration.result != nil {
		return
	}
	p := &c.settings
	u.Blur()
	p.shown.Set(false)
	c.startPage.shown.Set(p.fromStart)
	c.startPage.work.Set(!p.fromStart)
	if !p.fromStart {
		c.syncInspector()
	}
	focus := "draft"
	if p.fromStart {
		focus = "start-prompt"
	}
	if p.focus == "terminal-screen" || p.focus == "preview-url" {
		focus = p.focus
	}
	u.Post(func() { u.FocusWidget(focus) })
}

func (c *chats) settingsKey(u *f.UI, k f.Key, m f.Modifiers) bool {
	if u.Visible("vault-confirm") {
		return false
	}
	if (m.Control || m.Meta) && k == f.KeyComma && !c.palette.Get() {
		if c.settings.shown.Get() {
			c.leaveSettings(u)
		} else {
			c.showSettings(u)
		}
		return true
	}
	if !c.settings.shown.Get() {
		return false
	}
	if k == f.KeyEscape {
		c.settingsBack(u)
		return true
	}
	if m.Control || m.Meta {
		switch k {
		case f.KeyS:
			c.applySettings(u)
			return true
		case f.KeyF:
			u.FocusWidget("settings-search")
			return true
		}
	}
	return false
}

func (c *chats) applySettings(u *f.UI) {
	p := &c.settings
	if p.editor.Dirty() == 0 {
		return
	}
	u.Blur()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := p.editor.Apply(ctx); err != nil {
		p.notice.Set(err.Error())
		return
	}
	c.updateTarget(ctx)
	p.notice.Set("Saved for new sessions")
	c.drawSettings(u, false)
}

// Review is a temporary view of all edits, independent of the current search.
func (c *chats) settingsBack(u *f.UI) {
	if !c.settings.reviewing {
		c.leaveSettings(u)
		return
	}
	u.Blur()
	c.restoreSettingsResults(u)
}

func (c *chats) restoreSettingsResults(u *f.UI) {
	p := &c.settings
	p.reviewing = false
	p.query.Set(p.beforeReviewQuery)
	c.renderSettings(u, p.beforeReviewY)
}

func (c *chats) settingsLayout(u *f.UI) f.Element {
	p := &c.settings
	choose := func(key string) {
		u.Blur()
		p.reviewing = false
		p.section.Set(key)
		p.query.Set("")
		c.drawSettings(u, true)
	}
	var menu []f.Element
	var opts []f.SelectOption
	for idx, section := range sections {
		if section.key == "agents" || section.key == "desktop" {
			menu = append(menu, rule().Margin(spaceSM, 0))
		}
		opts = append(opts, f.SelectOption{Label: section.title, Value: section.key})
		button := f.NewButton(section.title, f.ButtonProps{
			Variant: f.Ghost, Icons: f.IconSlots{Leading: section.icon},
			OnClick: func() { choose(section.key) },
		}).ID(fmt.Sprintf("category-%d", idx)).FontSize(controlSize).Height(f.TextPx(36)).NoShrink()
		button.Widget.LabelStart = true
		menu = append(menu, button)
	}
	scope := func(name string, sc prefs.Scope) f.Element {
		return f.Button(name).ID("scope-" + sc.String()).Small().Variant(f.Ghost).NoShrink().OnClick(func() {
			if p.editor.Scope == sc {
				return
			}
			if p.editor.Dirty() != 0 {
				p.notice.Set("Apply or discard changes before switching scope")
				return
			}
			p.editor.Scope = sc
			p.notice.Set("Applies to new sessions")
			c.drawSettings(u, true)
		})
	}
	search := f.Input().ID("settings-search").Icon("search").AccessibleName("Search settings").Placeholder("Search settings").
		BindValue(p.query).OnChange(func(q string) {
		p.query.Set(q)
		p.reviewing = false
		c.drawSettings(u, true)
	}).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0))
	clear := iconAction("settings-clear", "Clear search", lucide.X, func() {
		choose(p.section.Get())
		u.Post(func() { u.FocusWidget("settings-search") })
	}).BindVisible(f.Computed(p.query, func(q string) bool { return q != "" }))
	return f.FlexColumn(
		topBar("settings-header",
			iconAction("settings-back", "Back · Esc", lucide.ArrowLeft, func() { c.settingsBack(u) }),
			chromeHeading("Settings"),
			chromeText("", muted).ID("settings-workspace").BindText(p.workspace).MinWidth(f.Px(0)).Grow(1),
			scope("Global", prefs.ScopeGlobal).WithTooltip("Defaults for all workspaces"),
			scope("Workspace", prefs.ScopeWorkspace),
		), rule(),
		f.FlexRow(
			f.FlexColumn(f.FlexColumn(menu...).Gap(spaceXS), space(),
				rule(), chromeText("New sessions", muted).FontSize(metaSize),
				chromeText("", steel).ID("settings-target").BindText(c.model).MinWidth(f.Px(0)),
			).Gap(spaceSM).Padding(spaceLG, spaceMD).Width(f.TextPx(232)).NoShrink().BindVisible(p.wide).Background(f.Solid(raised)),
			f.FlexColumn(
				f.FlexColumn(
					f.FlexRow(f.Select().ID("settings-category").Options(opts).BindValue(p.section).OnChange(choose).BindVisible(p.narrow).Width(f.TextPx(186)),
						search, clear,
					).Gap(spaceSM).Align(f.AlignCenter).NoShrink(),
					f.FlexColumn(
						chromeHeading("").ID("settings-title").BindText(p.title).FontSize(18),
						chromeText("", muted).ID("settings-description").BindText(p.description).MinWidth(f.Px(0)),
					).Gap(spaceXS).NoShrink(),
					rule(), f.FlexColumn().ID("settings-fields").Grow(1).Basis(f.Px(0)),
				).Width(f.Percent(100)).MaxWidth(f.TextPx(960)).AlignSelf(f.AlignCenter).Grow(1).Basis(f.Px(0)).Gap(spaceMD),
			).Padding(spaceLG, 2*spaceMD).MinWidth(f.Px(0)).Grow(1).Basis(f.Px(0)),
		).Grow(1).Basis(f.Px(0)), rule(),
		f.FlexRow(
			chromeText("", muted).ID("settings-notice").BindText(p.notice).Grow(1).MinWidth(f.Px(0)),
			f.Button("Review").ID("settings-review").BindText(p.reviewLabel).
				BindVisible(f.Computed(p.reviewLabel, func(label string) bool { return label != "" })).Small().Variant(f.Outline).OnClick(func() {
				if p.reviewing {
					c.settingsBack(u)
					return
				}
				u.Blur()
				list, _ := u.Lookup("settings-scroll")
				p.beforeReviewQuery, p.beforeReviewY = p.query.Get(), list.ScrollY
				p.reviewing = true
				p.query.Set("")
				p.changed()
				c.drawSettings(u, true)
			}),
			f.Button("Discard").ID("settings-discard").Variant(f.Ghost).BindEnabled(p.dirty).OnClick(func() {
				u.Blur()
				p.editor.Discard()
				p.notice.Set("Changes discarded")
				c.drawSettings(u, false)
			}),
			f.Button("Apply").ID("settings-apply").WithTooltip("Apply changes · Ctrl+S").BindEnabled(p.dirty).OnClick(func() { c.applySettings(u) }),
		).Gap(spaceSM).Align(f.AlignCenter).Padding(spaceSM, spaceMD).NoShrink().Background(f.Solid(raised)),
	).ID("settings-view").BindVisible(p.shown).Grow(1).Basis(f.Px(0)).Background(f.Solid(carbon))
}

// Only rebuild the editor rows at a breakpoint. The staged values remain in
// the editor, and an in-progress input keeps its selection across the reflow.
func (c *chats) layoutSettings(u *f.UI, wide bool) {
	p := &c.settings
	if p.wide.Get() == wide {
		return
	}
	p.wide.Set(wide)
	p.narrow.Set(!wide)
	if !p.shown.Get() {
		return
	}
	id := u.Focused()
	anchor, caret, editing := u.Selection(id)
	c.drawSettings(u, false)
	if strings.HasPrefix(id, "setting-") && u.FocusWidget(id) && editing {
		_ = u.SetSelection(id, anchor, caret)
	}
}

func (p *settingsView) syncPending() {
	n := p.editor.Dirty()
	p.dirty.Set(n > 0)
	switch {
	case p.reviewing:
		p.reviewLabel.Set("Back to settings")
	case n == 0:
		p.reviewLabel.Set("")
	default:
		p.reviewLabel.Set(fmt.Sprintf("Review (%d)", n))
	}
}

func (p *settingsView) changed() {
	p.syncPending()
	if !p.dirty.Get() {
		p.notice.Set("No pending changes")
		return
	}
	p.notice.Set(fmt.Sprintf("%d pending · %s", p.editor.Dirty(), p.editor.Scope.String()))
}

func (p *settingsView) origin(field preferences.Field) string {
	_, source := p.editor.Value(field)
	if p.editor.Pending(field.Key) && source != "edited" {
		return "reset → " + source
	}
	return source
}

func (c *chats) drawSettings(u *f.UI, top bool) {
	p := &c.settings
	if len(p.editor.Fields) == 0 {
		return
	}
	if p.reviewing && p.editor.Dirty() == 0 {
		c.restoreSettingsResults(u)
		return
	}
	offset := 0.0
	if old, ok := u.Lookup("settings-scroll"); ok && !top {
		offset = old.ScrollY
	}
	c.renderSettings(u, offset)
}

func (c *chats) renderSettings(u *f.UI, offset float64) {
	p := &c.settings
	section := p.section.Get()
	search := strings.ToLower(strings.TrimSpace(p.query.Get()))
	terms := strings.Fields(search)
	match := func(text string) bool {
		text = strings.ToLower(text)
		for _, term := range terms {
			if !strings.Contains(text, term) {
				return false
			}
		}
		return true
	}
	style := func(id string, active bool) {
		w, _ := u.Lookup(id)
		w.Variant, w.AccentColor = f.Ghost, muted
		if active {
			w.Variant, w.AccentColor = f.Secondary, steel
		}
	}
	for idx, category := range sections {
		style(fmt.Sprintf("category-%d", idx), section == category.key && search == "" && !p.reviewing)
		if section == category.key {
			p.title.Set(category.title)
			p.description.Set(category.description)
		}
	}
	style("scope-workspace", p.editor.Scope == prefs.ScopeWorkspace)
	style("scope-global", p.editor.Scope == prefs.ScopeGlobal)
	workspace, _ := u.Lookup("scope-workspace")
	workspace.Tooltip = p.root
	if p.editor.Scope == prefs.ScopeGlobal {
		p.workspace.Set("Global defaults")
	} else {
		p.workspace.Set(filepath.Base(p.root))
	}
	p.syncPending()
	var rows []f.Element
	height := 0
	add := func(row f.Element, h int) {
		rows = append(rows, row.Height(f.TextPx(float64(h))).NoShrink())
		height += h
	}
	if !p.reviewing && (section == "providers" || search != "") {
		for _, provider := range p.editor.Providers {
			if !match("providers " + provider.Name + " " + provider.Status) {
				continue
			}
			shade := steel
			if provider.Status == "configured" || provider.Status == "local" {
				shade = sage
			}
			add(f.FlexRow(
				label(provider.Name, ink).MinWidth(f.Px(0)).Grow(1).Basis(f.Px(0)),
				chromeText(provider.Status, shade).FontSize(metaSize).Width(f.TextPx(134)).NoShrink(),
				iconAction("use-"+provider.Name, "Use "+provider.Name, lucide.ArrowRight, func() {
					p.editor.Set(prefs.KeyProvider, provider.Name)
					p.changed()
					p.section.Set("models & routing")
					p.query.Set("")
					c.drawSettings(u, true)
				}).Disabled(provider.Status == "disabled" || provider.Name == "claude-code" && p.editor.Scope == prefs.ScopeGlobal),
			).Gap(spaceLG).Padding(0, spaceSM).Align(f.AlignCenter), 42)
		}
	}
	if !p.reviewing && (section == "mcp servers" || search != "") {
		if len(p.editor.Servers) == 0 && search == "" {
			add(chromeText("No registered servers", muted), 36)
		}
		for _, server := range p.editor.Servers {
			if match("mcp servers " + server) {
				add(label(server, steel), 36)
			}
		}
	}
	if !p.reviewing && (section == "desktop" || search != "") {
		if match("desktop ui scale zoom size magnification") {
			add(c.zoom.controls(u), 48)
		}
		if match("desktop skip launcher welcome screen on startup") {
			add(f.FlexRow(
				chromeText("Skip launcher on startup", ink).Weight(headingWeight), space(),
				f.Checkbox().ID("settings-skip-start").AccessibleName("Skip launcher on startup").BindChecked(c.startPage.skip).OnChange(c.startPage.savePreference),
			).Align(f.AlignCenter).Gap(spaceSM), 48)
		}
	}
	for _, field := range p.editor.Fields {
		if p.reviewing {
			if !p.editor.Pending(field.Key) {
				continue
			}
		} else if (search == "" && field.Section != section) || !match(field.Section+" "+field.Key+" "+field.Label+" "+field.Help) {
			continue
		}
		rowHeight := 102
		if p.wide.Get() && field.Key != prefs.KeyCredentialProtection {
			rowHeight = 72
		}
		add(c.settingRow(u, field), rowHeight)
	}
	if p.reviewing {
		p.title.Set("Pending changes")
		p.description.Set("Apply saves these changes together. Discard restores the saved values.")
	} else if search != "" {
		p.title.Set("Search results")
		p.description.Set(fmt.Sprintf("%d result%s across all categories", len(rows), plural(len(rows))))
	}
	if len(rows) == 0 {
		add(chromeText("No matches. Try another name or setting key.", muted), 40)
	}
	if _, ok := u.Lookup("settings-scroll"); ok {
		if err := u.RemoveTree("settings-scroll"); err != nil {
			p.notice.Set("cannot refresh settings")
			return
		}
	}
	p.contentHeight = float64(height)
	content := f.FlexColumn(rows...).Padding(0, 12, 0, 0).Fluid().Height(f.TextPx(p.contentHeight))
	scroll := f.NewScrollArea(f.ScrollAreaProps{ContentHeight: p.contentHeight * u.TextScale(), Offset: f.ScrollOffset{Y: offset}}, content).ID("settings-scroll").Grow(1).Basis(f.Px(0)).Fluid()
	if err := u.AddChildTree("settings-fields", scroll); err != nil {
		p.notice.Set("cannot display settings: " + err.Error())
	}
}

func (c *chats) settingRow(u *f.UI, field preferences.Field) f.Element {
	p := &c.settings
	value, _ := p.editor.Value(field)
	if field.Key == prefs.KeyCredentialProtection {
		return c.protectionRow(u, field, value)
	}
	source := f.NewProperty(p.origin(field))
	key := field.Key
	change := func(next string) {
		p.editor.Set(key, next)
		p.changed()
		source.Set(p.origin(field))
		if preferences.IsRoute(key) {
			u.Post(func() { c.drawSettings(u, false) })
		}
	}
	choices := field.Choices
	if preferences.IsRoute(key) {
		choices = nil
		if key != prefs.KeyProvider {
			choices = append(choices, prefs.ActiveModelTarget)
		}
		for _, provider := range p.editor.Providers {
			if provider.Status == "disabled" || provider.Name == "claude-code" && p.editor.Scope == prefs.ScopeGlobal {
				continue
			}
			choices = append(choices, provider.Name)
		}
	}
	var control f.Element
	switch {
	case len(choices) > 0:
		opts := make([]f.SelectOption, 0, len(choices))
		for _, v := range choices {
			opts = append(opts, f.SelectOption{Value: v, Label: v})
		}
		control = f.Select().Options(opts).Value(value).Placeholder(value).OnChange(change)
	default:
		control = f.Input().Value(value).Placeholder("inherit").OnChange(change)
	}
	controls := []f.Element{control.ID("setting-" + key).AccessibleName(field.Label).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0))}
	if route := preferences.ProviderKey(key); route != "" {
		name, _ := p.editor.Value(p.editor.Lookup(route))
		if name == prefs.ActiveModelTarget || name == "" {
			name, _ = p.editor.Value(p.editor.Lookup(prefs.KeyProvider))
		}
		for _, provider := range p.editor.Providers {
			if provider.Name != name || len(provider.Models) == 0 {
				continue
			}
			var models []f.SelectOption
			for _, v := range provider.Models {
				models = append(models, f.SelectOption{Label: v, Value: v})
			}
			controls = append(controls, f.Select().ID("models-"+key).AccessibleName("Catalog for "+field.Label).Options(models).Placeholder("Catalog").Width(f.TextPx(108)).OnChange(func(v string) { change(v); u.Post(func() { c.drawSettings(u, false) }) }))
		}
	}
	controls = append(controls, iconAction("reset-"+key, "Reset "+field.Label, lucide.RotateCcw, func() {
		p.editor.Reset(key)
		p.changed()
		c.drawSettings(u, false)
	}).BindEnabled(f.Computed(source, func(origin string) bool {
		return origin == "edited" || origin == p.editor.Scope.String()
	})))
	name := strings.ToUpper(field.Label[:1]) + field.Label[1:]
	if key == prefs.KeyLiteLLMBaseURL {
		name = "LiteLLM URL"
	}
	caption := f.FlexColumn(
		f.FlexRow(chromeHeading(name).WithTooltip(field.Key),
			chromeText("", mauve).ID("origin-"+key).BindText(source).FontSize(metaSize).NoShrink(),
		).Gap(spaceSM).Align(f.AlignCenter),
		chromeText(field.Help, muted).FontSize(metaSize).WithTooltip(field.Help).MinWidth(f.Px(0)),
	).Gap(spaceXS).MinWidth(f.Px(0))
	inputs := f.FlexRow(controls...).Gap(spaceSM).Align(f.AlignCenter).MinWidth(f.Px(0))
	if p.wide.Get() {
		return f.FlexColumn(f.FlexRow(
			caption.Grow(1).Basis(f.Px(0)), inputs.Width(f.Percent(44)),
		).Gap(spaceLG).Align(f.AlignCenter).Grow(1), rule())
	}
	return f.FlexColumn(caption, inputs, rule()).Gap(spaceXS).Padding(spaceXS, 0)
}
