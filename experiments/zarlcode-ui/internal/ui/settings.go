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
var sections = []struct{ title, description string }{
	{"providers", "Available backends and credential status. No connections are opened here."},
	{"models & routing", "Choose the main target and overrides for plan and build mode."},
	{"response", "Tune reasoning, output detail and speed for supported models."},
	{"context & limits", "Control token headroom, compaction and turn limits."},
	{"agents", "Set delegation limits and defaults for explore, verify and implement tasks."},
	{"tools & processes", "Configure tool execution, output and background jobs."},
	{"guardrails", "Manage checks around edits, verification and shell commands."},
	{"web & browser", "Control search, browser visibility and computer tools."},
	{"mcp servers", "Review registered servers and how their tools are exposed."},
	{"desktop", "Startup and interface preferences for this desktop and the terminal client."},
	{"diagnostics & updates", "Tracing, profiling and update preferences for the terminal client."},
}

type settingsView struct {
	shown, wide, narrow, dirty                 *f.Property[bool]
	query, section, title, description, notice *f.Property[string]
	editor                                     preferences.Editor
	migration                                  migration
	fromStart                                  bool
	focus                                      string
	contentHeight                              float64
}

func newSettingsView() settingsView {
	return settingsView{shown: f.NewProperty(false), wide: f.NewProperty(true), narrow: f.NewProperty(false), dirty: f.NewProperty(false), query: f.NewProperty(""), section: f.NewProperty(sections[0].title), title: f.NewProperty(""), description: f.NewProperty(""), notice: f.NewProperty("")}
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
		p.editor = editor
		p.notice.Set("changes apply to new sessions")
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
		c.leaveSettings(u)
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
	p.notice.Set("saved  ·  new sessions use these settings")
	c.drawSettings(u, false)
}

func (c *chats) settingsLayout(u *f.UI) f.Element {
	p := &c.settings
	choose := func(title string) { u.Blur(); p.section.Set(title); p.query.Set(""); c.drawSettings(u, true) }
	var menu []f.Element
	var opts []f.SelectOption
	for idx, section := range sections {
		opts = append(opts, f.SelectOption{Label: section.title, Value: section.title})
		menu = append(menu, f.Button(section.title).ID(fmt.Sprintf("category-%d", idx)).TextAlign(f.TextAlignStart).Variant(f.Ghost).Height(f.TextPx(34)).NoShrink().OnClick(func() { choose(section.title) }))
	}
	scope := func(name string, sc prefs.Scope) f.Element {
		return f.Button(name).ID("scope-" + name).Small().Variant(f.Ghost).OnClick(func() {
			if p.editor.Scope == sc {
				return
			}
			if p.editor.Dirty() != 0 {
				p.notice.Set("apply or discard edits before switching scope")
				return
			}
			p.editor.Scope = sc
			if sc == prefs.ScopeGlobal {
				p.notice.Set("global defaults  ·  workspace overrides take priority")
			} else {
				p.notice.Set("workspace  ·  " + filepath.Base(c.launch.Root))
			}
			c.drawSettings(u, true)
		})
	}
	return f.FlexColumn(
		topBar("settings-header",
			iconAction("settings-back", "Back · Esc", lucide.ArrowLeft, func() { c.leaveSettings(u) }),
			chromeHeading("Settings"), space(),
			chromeText("New sessions", muted).FontSize(metaSize).BindVisible(p.wide),
			chromeText("", steel).ID("settings-target").BindText(c.model).FontSize(metaSize).MinWidth(f.Px(0)),
			scope("global", prefs.ScopeGlobal), scope("workspace", prefs.ScopeWorkspace).WithTooltip(c.launch.Root),
		), rule(),
		f.FlexRow(
			f.FlexColumn(chromeHeading("Preferences"), f.FlexColumn(menu...).Gap(spaceXS), space(), label("Esc  Back", muted), label("Ctrl+S  Apply", muted)).Gap(spaceMD).Padding(spaceLG, spaceMD).Width(f.TextPx(224)).NoShrink().BindVisible(p.wide).Background(f.Solid(raised)),
			f.FlexColumn(
				f.FlexRow(f.Select().ID("settings-category").Options(opts).BindValue(p.section).OnChange(choose).BindVisible(p.narrow).Width(f.TextPx(174)),
					f.Input().ID("settings-search").Icon("search").AccessibleName("Search settings").Placeholder("search settings…").BindValue(p.query).OnChange(func(q string) { p.query.Set(q); c.drawSettings(u, true) }).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0)),
				).Gap(10).NoShrink(),
				chromeHeading("").ID("settings-title").BindText(p.title).NoShrink(),
				label("", steel).BindText(p.description).NoShrink(), rule(),
				f.FlexColumn().ID("settings-fields").Grow(1).Basis(f.Px(0)),
			).Padding(spaceLG).Gap(spaceMD).MinWidth(f.Px(0)).Grow(1).Basis(f.Px(0)),
		).Grow(1).Basis(f.Px(0)), rule(),
		f.FlexRow(label("", amber).ID("settings-notice").BindText(p.notice).Grow(1).MinWidth(f.Px(0)),
			f.Button("Discard").ID("settings-discard").Variant(f.Ghost).BindEnabled(p.dirty).OnClick(func() { u.Blur(); p.editor.Discard(); p.notice.Set("edits discarded"); c.drawSettings(u, false) }),
			f.Button("Apply").ID("settings-apply").BindEnabled(p.dirty).OnClick(func() { c.applySettings(u) }),
		).Gap(spaceSM).Align(f.AlignCenter).Padding(spaceXS, spaceMD).NoShrink().Background(f.Solid(raised)),
	).ID("settings-view").BindVisible(p.shown).Grow(1).Basis(f.Px(0)).Background(f.Solid(carbon))
}

func (p *settingsView) changed() {
	n := p.editor.Dirty()
	p.dirty.Set(n > 0)
	if n == 0 {
		p.notice.Set("no pending changes")
		return
	}
	p.notice.Set(fmt.Sprintf("%d pending  ·  %s", n, p.editor.Scope.String()))
}

func (c *chats) drawSettings(u *f.UI, top bool) {
	p := &c.settings
	if len(p.editor.Fields) == 0 {
		return
	}
	section := p.section.Get()
	search := strings.ToLower(strings.TrimSpace(p.query.Get()))
	match := func(text string) bool { return strings.Contains(strings.ToLower(text), search) }
	style := func(id string, active bool) {
		w, _ := u.Lookup(id)
		w.Variant, w.AccentColor = f.Ghost, muted
		if active {
			w.Variant, w.AccentColor = f.Secondary, steel
		}
	}
	for idx, category := range sections {
		style(fmt.Sprintf("category-%d", idx), section == category.title && search == "")
		if section == category.title {
			p.title.Set(section)
			p.description.Set(category.description)
		}
	}
	style("scope-workspace", p.editor.Scope == prefs.ScopeWorkspace)
	style("scope-global", p.editor.Scope == prefs.ScopeGlobal)
	p.dirty.Set(p.editor.Dirty() > 0)
	var rows []f.Element
	height := 0
	add := func(row f.Element, h int) {
		rows = append(rows, row.Height(f.TextPx(float64(h))).NoShrink())
		height += h
	}
	if section == "providers" || search != "" {
		for _, provider := range p.editor.Providers {
			if !match("providers " + provider.Name + " " + provider.Status) {
				continue
			}
			shade := steel
			if provider.Status == "configured" || provider.Status == "local" {
				shade = sage
			}
			add(f.FlexRow(label(provider.Name, ink).MinWidth(f.Px(0)), space(), label(provider.Status, shade),
				f.Button("Select").ID("use-"+provider.Name).Small().Variant(f.Ghost).Disabled(provider.Status == "disabled" || provider.Name == "claude-code" && p.editor.Scope == prefs.ScopeGlobal).OnClick(func() {
					p.editor.Set(prefs.KeyProvider, provider.Name)
					p.changed()
					p.section.Set("models & routing")
					p.query.Set("")
					c.drawSettings(u, true)
				}),
			).Gap(16).Padding(4, 10).Align(f.AlignCenter), 44)
		}
	}
	if section == "mcp servers" && search == "" {
		if len(p.editor.Servers) == 0 {
			add(label("no registered servers", muted), 36)
		}
		for _, server := range p.editor.Servers {
			add(label(server, steel), 36)
		}
	}
	if (section == "desktop" || search != "") && match("desktop ui scale zoom size magnification") {
		add(c.zoom.controls(u), 48)
	}
	if section == "desktop" && search == "" {
		add(f.FlexRow(f.Checkbox().ID("settings-skip-start").BindChecked(c.startPage.skip).OnChange(c.startPage.savePreference), label("skip launcher on startup", ink), space(), label("saved immediately", steel)).Align(f.AlignCenter).Gap(8), 48)
	}
	for _, field := range p.editor.Fields {
		if search == "" && field.Section != section || !match(field.Section+" "+field.Key+" "+field.Label+" "+field.Help) {
			continue
		}
		add(c.settingRow(u, field), 98)
	}
	if search != "" {
		p.title.Set("search results")
		p.description.Set(fmt.Sprintf("%d matches  ·  all categories", len(rows)))
	}
	if len(rows) == 0 {
		add(label("no matching settings", muted), 40)
	}
	offset := 0.0
	if old, ok := u.Lookup("settings-scroll"); ok {
		if !top {
			offset = old.ScrollY
		}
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
	value, origin := p.editor.Value(field)
	if field.Key == prefs.KeyCredentialProtection {
		return c.protectionRow(u, field, value)
	}
	source := f.NewProperty(origin)
	key := field.Key
	change := func(next string) {
		p.editor.Set(key, next)
		p.changed()
		_, origin := p.editor.Value(field)
		source.Set(origin)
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
			controls = append(controls, f.Select().ID("models-"+key).Options(models).Placeholder("catalog").Width(f.Px(150)).OnChange(func(v string) { change(v); u.Post(func() { c.drawSettings(u, false) }) }))
		}
	}
	controls = append(controls, f.Button("reset").ID("reset-"+key).Small().Variant(f.Ghost).OnClick(func() { p.editor.Reset(key); p.changed(); c.drawSettings(u, false) }))
	return f.FlexColumn(
		f.FlexRow(f.Text(field.Label).Color(ink).Weight(600).FontSize(14).Truncate().MinWidth(f.Px(0)).WithTooltip(field.Key), space(), label("", mauve).BindText(source)).Align(f.AlignCenter),
		label(field.Help, muted).WithTooltip(field.Help),
		f.FlexRow(controls...).Gap(8).Align(f.AlignCenter), rule(),
	).Gap(5).Padding(3, 2)
}
