package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	backends "github.com/zarldev/zarlmono/zkit/ai/llm/backends"
)

const providerModelFetchTimeout = 6 * time.Second

// providersDialog lists every provider (built-in + custom) and manages
// them: set the active one, edit its vault-stored API key, fetch its model
// list, add a custom OpenAI-compatible provider, or delete a custom one.
// API keys are account-level credentials, so they're stored at global scope.
type providersDialog struct {
	ctx    context.Context
	s      *engine.Settings
	defs   []backends.ProviderDefinition
	hasKey map[string]bool
	active string
	cursor int

	editing  bool // editing the selected provider's API key
	editor   composer
	status   string
	statusAt time.Time // when status was last set, for the host's footer toast

	adding   bool        // provider definition or gateway form is open
	addEds   [6]composer // name, base URL, default model, reasoning, context window, price/M
	addIdx   int
	editOrig string // non-empty when the form is editing this existing provider

	oauthBusy bool   // an OAuth sign-in is awaiting the browser callback
	oauthURL  string // the sign-in URL (shown for manual copy)

	modelsProvider string // provider awaiting/ascribing an async model fetch
	modelPicker    *listPicker
	pendingTarget  *prefs.ModelSelection
	routeProtocol  *routeProtocolEditor
	routeCache     *routeCacheEditor
}

func (d *providersDialog) summary() string {
	return fmt.Sprintf("%d providers · active %s", len(d.defs), d.active)
}

var providerAddLabels = [6]string{"name", "base url", "default model", "reasoning", "context window", "price /M (in/out)"}

// inSubMode reports whether the panel owns Esc rather than returning focus to
// settings navigation.
func (d *providersDialog) inSubMode() bool {
	return d.editing || d.adding || d.oauthBusy || d.routeProtocol != nil || d.routeCache != nil
}

// isOAuthProvider reports whether a provider authenticates via OAuth (a
// browser sign-in + token source) rather than a static API key.
func isOAuthProvider(name string) bool {
	id, err := llm.ParseLLMProvider(name)
	if err != nil {
		return false
	}
	return id == backends.NameOpenAICodex || id == backends.NameClaudeCode
}

// beginOAuth puts the dialog into the awaiting-callback state with the
// sign-in URL on display.
func (d *providersDialog) beginOAuth(url string) {
	d.oauthBusy = true
	d.oauthURL = url
	d.status, d.statusAt = "opening browser to sign in…", time.Now()
}

// onOAuthResult clears the awaiting state and reports the outcome.
func (d *providersDialog) onOAuthResult(account string, err error) {
	d.oauthBusy = false
	d.oauthURL = ""
	switch {
	case err != nil:
		d.status = "sign-in failed: " + err.Error()
	case account != "":
		d.status = "signed in (account " + account + ")"
	default:
		d.status = "signed in"
	}
	d.statusAt = time.Now()
	d.refresh()
}

func (d *providersDialog) onOAuthCancelled() {
	d.oauthBusy = false
	d.oauthURL = ""
	d.status = "sign-in cancelled"
	d.statusAt = time.Now()
}

// footerHint is the key legend the host surface shows in its footer while the
// providers pane is focused — sub-mode aware.
func (d *providersDialog) footerHint() string {
	if d.routeProtocol != nil {
		return "enter save/read · tab next · esc cancel · pgup/pgdown scroll"
	}
	if d.routeCache != nil {
		return "enter save/read · tab next · esc cancel · pgup/pgdown scroll"
	}
	if d.cur().AdapterType == backends.AdapterTypes.LITELLM {
		return "c cache markers · r route protocol · enter key · a active · m models · n new · e edit · x delete · esc back"
	}
	switch {
	case d.modelPicker != nil:
		return keyLegend(keyHint{"↵", "select"}, keyHint{"esc", "cancel"})
	case d.editing:
		return keyLegend(keyHint{label: "type key"}, keyHint{"enter", "save"}, keyHint{"esc", "cancel"})
	case d.adding && d.gatewayForm():
		return keyLegend(keyHint{"ctrl+u", "clear"}, keyHint{"enter", "save"}, keyHint{"esc", "cancel"})
	case d.adding:
		return keyLegend(keyHint{"tab", "field"}, keyHint{"enter", "next/save"}, keyHint{"esc", "cancel"})
	case d.oauthBusy:
		return keyLegend(keyHint{label: "waiting for the browser callback…"}, keyHint{"esc", "cancel"})
	case d.cur().Name == backends.NameClaudeCode.String():
		return keyLegend(keyHint{"enter", "runs `claude setup-token`"}, keyHint{"a", "active"}, keyHint{"m", "models"}, keyHint{"esc", "back"})
	case d.cur().AdapterType == backends.AdapterTypes.ANTHROPICCOMPATIBLE:
		return "c cache markers · enter key · a active · m models · n new · e edit · x delete · esc back"
	default:
		return keyLegend(keyHint{"↵", "key/sign-in"}, keyHint{"a", "active"}, keyHint{"m", "models"},
			keyHint{"n", "new"}, keyHint{"e", "edit"}, keyHint{"x", "delete"}, keyHint{"esc", "back"})
	}
}

func newProvidersDialog(ctx context.Context, s *engine.Settings) *providersDialog {
	d := &providersDialog{ctx: ctx, s: s, hasKey: map[string]bool{}}
	d.refresh()
	return d
}

func (d *providersDialog) refresh() {
	if d.s == nil || d.s.Registry == nil {
		return
	}
	ctx := d.ctx
	// Reload the merged view from the store: registry.Delete persists but
	// doesn't refresh the in-memory catalogue (unlike UpsertProvider), so
	// reload here keeps the list truthful after a delete.
	_ = d.s.Registry.Reload(ctx)
	d.defs = d.s.Registry.All()
	d.hasKey = map[string]bool{}
	if d.s.Svc != nil {
		if names, err := d.s.Svc.ListKeys(ctx, prefs.ScopeEffective); err == nil {
			for _, n := range names {
				d.hasKey[n] = true
			}
		}
		if sv, err := d.s.Svc.GetSetting(ctx, prefs.ScopeEffective, prefs.KeyProvider); err == nil {
			d.active = sv.Value
		}
	}
	if d.cursor >= len(d.defs) {
		d.cursor = len(d.defs) - 1
	}
	if d.cursor < 0 {
		d.cursor = 0
	}
}

func (d *providersDialog) cur() backends.ProviderDefinition {
	if d.cursor < 0 || d.cursor >= len(d.defs) {
		return backends.ProviderDefinition{}
	}
	return d.defs[d.cursor]
}

// handleKey runs the inner key logic and timestamps any resulting status
// change so the host surface's footer toast can age it out.
func (d *providersDialog) handleKey(msg tea.KeyPressMsg) action {
	before := d.status
	a := d.handleKeyInner(msg)
	if d.status != before {
		d.statusAt = time.Now()
	}
	return a
}

func (d *providersDialog) handleKeyInner(msg tea.KeyPressMsg) action {
	if d.routeProtocol != nil {
		return d.handleRouteProtocolKey(msg)
	}
	if d.routeCache != nil {
		return d.handleRouteCacheKey(msg)
	}
	if d.oauthBusy {
		if msg.String() == "esc" {
			return actionCancelOAuthLogin{}
		}
		return actionNone{}
	}
	if d.modelPicker != nil {
		return d.handleModelPickerKey(msg)
	}
	if d.editing {
		return d.handleKeyEdit(msg)
	}
	if d.adding {
		return d.handleAddKey(msg)
	}
	switch msg.String() {
	case "esc", "q":
		return actionClose{}
	case "up", "k":
		if d.cursor > 0 {
			d.cursor--
		}
	case "down", "j":
		if d.cursor < len(d.defs) {
			d.cursor++
		}
	case "enter":
		if d.cursor == len(d.defs) {
			d.openAddForm()
			return actionNone{}
		}
		if isOAuthProvider(d.cur().Name) {
			return d.startSignIn()
		}
		d.startKeyEdit()
	case "r":
		if d.cur().AdapterType == backends.AdapterTypes.LITELLM {
			return actionEditRouteProtocol{}
		}
	case "c":
		if d.cur().AdapterType == backends.AdapterTypes.LITELLM || d.cur().AdapterType == backends.AdapterTypes.ANTHROPICCOMPATIBLE {
			return actionEditRouteCache{}
		}
	case "e":
		if d.cursor < len(d.defs) {
			d.startEditProvider()
		}
	case "a":
		if d.cursor < len(d.defs) {
			return d.setActive()
		}
	case "m":
		if d.cursor < len(d.defs) {
			return d.fetchModels()
		}
	case "n":
		d.openAddForm()
	case "x", "delete":
		if d.cursor < len(d.defs) {
			d.deleteCustom()
		}
	}
	return actionNone{}
}

func (d *providersDialog) gatewayForm() bool {
	return d.editOrig == llm.LLMProviders.LITELLM.String() && d.cur().Builtin
}

func (d *providersDialog) handleAddKey(msg tea.KeyPressMsg) action {
	if d.gatewayForm() {
		if msg.String() == "ctrl+u" {
			d.addEds[0] = composer{}
			return actionNone{}
		}
		closeForm := func() { d.adding = false; d.editOrig = ""; d.status = "" }
		return handleAddFormKey(msg, d.addEds[:1], &d.addIdx, closeForm, func() {
			if err := d.s.Svc.SetLiteLLMBaseURL(d.ctx, d.addEds[0].text()); err != nil {
				d.status = "save: " + err.Error()
				return
			}
			closeForm()
			d.status = "LiteLLM gateway saved (workspace) · restart to apply"
		})
	}
	return handleAddFormKey(msg, d.addEds[:], &d.addIdx, func() { d.adding = false; d.editOrig = "" }, d.submitAdd)
}

// openAddForm opens the inline form blank, for adding a new provider.
func (d *providersDialog) openAddForm() {
	d.adding = true
	d.editOrig = ""
	d.addEds = [6]composer{}
	d.addIdx = 0
	d.status = ""
}

// parseCostPerM parses a "in/out" price string (USD per 1M tokens). Blank or
// unparseable yields 0/0 (unmetered).
func parseCostPerM(s string) (float64, float64) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0
	}
	var in, out float64
	parts := strings.SplitN(s, "/", 2)
	in, _ = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if len(parts) == 2 {
		out, _ = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	}
	if in < 0 {
		in = 0
	}
	if out < 0 {
		out = 0
	}
	return in, out
}

// formatCostPerM renders an "in/out" price string for the edit form, or "" when
// both are zero.
func formatCostPerM(in, out float64) string {
	if in == 0 && out == 0 {
		return ""
	}
	return strconv.FormatFloat(in, 'g', -1, 64) + "/" + strconv.FormatFloat(out, 'g', -1, 64)
}

// newComposer returns a text field pre-filled with s (cursor at end).
func newComposer(s string) composer {
	r := []rune(s)
	return composer{value: r, cursor: len(r)}
}

func (d *providersDialog) startEditProvider() {
	def := d.cur()
	if def.Builtin && def.AdapterType == backends.AdapterTypes.LITELLM {
		endpoint, err := d.s.Svc.LiteLLMBaseURL(d.ctx)
		invalid := errors.Is(err, prefs.ErrInvalidLiteLLMGateway)
		if err != nil && !invalid {
			d.status = "load: " + err.Error()
			return
		}
		if !invalid && endpoint == "" {
			builtin, _ := backends.Builtin(def.Name)
			endpoint = builtin.BaseURL
		}
		d.adding = true
		d.editOrig = def.Name
		d.addIdx = 0
		d.addEds[0] = newComposer(endpoint)
		d.status = ""
		if invalid {
			d.status = "Invalid saved gateway. Enter a trusted URL or leave blank to reset."
		}
		return
	}
	if def.Builtin {
		d.status = "built-in providers can't be edited"
		return
	}
	d.adding = true
	d.editOrig = def.Name
	win := ""
	if def.ContextWindow > 0 {
		win = strconv.Itoa(def.ContextWindow)
	}
	d.addEds = [6]composer{
		newComposer(def.Name),
		newComposer(def.BaseURL),
		newComposer(def.DefaultModel),
		newComposer(def.ReasoningHistory.String()),
		newComposer(win),
		newComposer(formatCostPerM(def.InputCostPerMTok, def.OutputCostPerMTok)),
	}
	d.addIdx = 0
	d.status = ""
}

// submitAdd upserts the custom OpenAI-compatible provider from the inline
// form and, on success, closes the form and refreshes the list.
func (d *providersDialog) submitAdd() {
	if d.s == nil || d.s.Registry == nil {
		d.adding = false
		return
	}
	name := strings.TrimSpace(d.addEds[0].text())
	// Reasoning policy is an enum; blank or unrecognised input defaults to
	// INLINE (today's behaviour). Thinking models (Moonshot/Kimi) take "field".
	reasoning, err := llm.ParseReasoningHistory(strings.TrimSpace(d.addEds[3].text()))
	if err != nil {
		reasoning = llm.ReasoningHistories.INLINE
	}
	// Context window is optional; blank or non-numeric means "auto" (0 →
	// fall back to the table/probe/default).
	window, _ := strconv.Atoi(strings.TrimSpace(d.addEds[4].text()))
	if window < 0 {
		window = 0
	}
	inCost, outCost := parseCostPerM(d.addEds[5].text())
	def := backends.ProviderDefinition{
		Name:              name,
		DisplayName:       name,
		AdapterType:       backends.AdapterTypes.OPENAICOMPATIBLE,
		BaseURL:           strings.TrimSpace(d.addEds[1].text()),
		DefaultModel:      strings.TrimSpace(d.addEds[2].text()),
		ReasoningHistory:  reasoning,
		ContextWindow:     window,
		InputCostPerMTok:  inCost,
		OutputCostPerMTok: outCost,
		Enabled:           true,
		Builtin:           false,
	}
	if err := d.s.Registry.UpsertProvider(d.ctx, def); err != nil {
		d.status = "save: " + err.Error()
		return
	}
	// An edit that renamed the provider upserts a new row, so drop the old
	// one. Its vault-stored key (if any) is keyed by name and is left behind —
	// re-enter the key under the new name.
	if d.editOrig != "" && d.editOrig != name {
		if err := d.s.Registry.Delete(d.ctx, d.editOrig); err != nil {
			d.status = "saved " + name + ", but old provider cleanup failed: " + err.Error()
			return
		}
	}
	verb := "added"
	if d.editOrig != "" {
		verb = "updated"
	}
	d.adding = false
	d.editOrig = ""
	d.status = name + " " + verb
	d.refresh()
}

// startSignIn requests an OAuth sign-in for the selected provider; the root
// turns the returned action into the browser + callback command.
func (d *providersDialog) startSignIn() action {
	if d.oauthBusy {
		return actionNone{}
	}
	return actionOAuthLogin{provider: d.cur().Name}
}

func (d *providersDialog) startKeyEdit() {
	def := d.cur()
	if !def.UsesAPIKey() {
		d.status = def.Name + " doesn't use an api key"
		return
	}
	if d.s == nil || d.s.Svc == nil {
		d.status = "credential service unavailable"
		return
	}
	d.editing = true
	d.editor = composer{}
}

func (d *providersDialog) handleKeyEdit(msg tea.KeyPressMsg) action {
	switch msg.String() {
	case "esc":
		d.editing = false
	case "enter":
		val := strings.TrimSpace(d.editor.submit())
		d.editing = false
		return d.commitKey(val)
	case "backspace":
		d.editor.backspace()
	case "left":
		d.editor.left()
	case "right":
		d.editor.right()
	default:
		if msg.Text != "" {
			d.editor.insert(msg.Text)
		}
	}
	return actionNone{}
}

// handlePaste inserts clipboard content into the active text field — the API
// key editor or the focused add-form field. Content is already single-line
// (the settings surface strips newlines before routing). No-op outside a
// text-entry sub-mode.
func (d *providersDialog) handlePaste(content string) {
	switch {
	case d.routeProtocol != nil && !d.routeProtocol.choosing:
		d.routeProtocol.alias.insert(content)
	case d.routeCache != nil && !d.routeCache.choosing:
		d.routeCache.alias.insert(content)
	case d.editing:
		d.editor.insert(content)
	case d.adding && d.addIdx >= 0 && d.addIdx < len(d.addEds):
		d.addEds[d.addIdx].insert(content)
	}
}

func (d *providersDialog) commitKey(val string) action {
	name := d.cur().Name
	ctx := d.ctx
	if val == "" {
		if err := d.s.Svc.DeleteKey(ctx, prefs.ScopeGlobal, name); err != nil {
			d.status = "clear key: " + err.Error()
		} else {
			d.status = name + " key cleared"
		}
		d.refresh()
		return actionNone{}
	}
	return actionSaveCredential{request: credentialSaveRequest{
		provider: name,
		value:    val,
		done: func(err error) {
			if err != nil {
				d.status = "save key: " + err.Error()
			} else {
				d.status = name + " key saved (global)"
			}
			d.statusAt = time.Now()
			d.refresh()
		},
	}}
}

func (d *providersDialog) setActive() action {
	if d.s == nil {
		return actionNone{}
	}
	name := d.cur().Name
	selection := d.s.DefaultModelSelection(name)
	d.status = "switching to " + providerModelLabel(selection.Provider, selection.Model) + "…"
	return actionSwitchTarget{selection: selection, done: d.targetDone(selection)}
}

func (d *providersDialog) fetchModels() action {
	if d.s == nil || d.s.Registry == nil {
		return actionNone{}
	}
	name := d.cur().Name
	d.modelsProvider = name
	d.status = "loading models for " + name + "…"
	return actionFetchModels{provider: name}
}

func (d *providersDialog) handleModelPickerKey(msg tea.KeyPressMsg) action {
	picker := d.modelPicker
	if picker == nil {
		return actionNone{}
	}
	a := picker.handleKey(msg)
	if _, ok := a.(actionClose); ok {
		d.modelPicker = nil
		d.modelsProvider = ""
		if d.pendingTarget != nil {
			selection := *d.pendingTarget
			d.pendingTarget = nil
			return actionSwitchTarget{selection: selection, done: d.targetDone(selection)}
		}
		if d.status == "" {
			d.status = "model selection cancelled"
		}
	}
	return actionNone{}
}

func (d *providersDialog) selectProviderModel(provider, model string) {
	if d.s == nil {
		d.status = "settings service unavailable"
		return
	}
	selection := prefs.ModelSelection{Provider: provider, Model: model}
	d.pendingTarget = &selection
	d.status = "switching to " + providerModelLabel(provider, model) + "…"
}

func (d *providersDialog) targetDone(selection prefs.ModelSelection) func(error) {
	return func(err error) {
		if err != nil {
			d.status = "provider switch: " + err.Error()
		} else {
			d.status = providerModelLabel(selection.Provider, selection.Model) + " active (workspace)"
		}
		d.statusAt = time.Now()
		d.refresh()
	}
}

func (d *providersDialog) onModelsLoaded(provider string, models []string, err error) bool {
	if provider == "" || provider != d.modelsProvider {
		return false
	}
	if err != nil {
		d.status = "fetch models: " + err.Error()
		d.modelsProvider = ""
		return true
	}
	if len(models) == 0 {
		d.status = provider + ": no models reported"
		d.modelsProvider = ""
		return true
	}
	current := ""
	if d.s != nil && d.s.Svc != nil {
		if sv, getErr := d.s.Svc.GetSetting(d.ctx, prefs.ScopeEffective, prefs.KeyModel); getErr == nil {
			current = sv.Value
		}
	}
	d.modelPicker = newListPicker("models · "+provider, models, current, func(model string) {
		d.selectProviderModel(provider, model)
	})
	d.status = fmt.Sprintf("%s: %d models", provider, len(models))
	return true
}

func (d *providersDialog) modelPickerLines(width int) []string {
	picker := d.modelPicker
	if picker == nil {
		return nil
	}
	start := 0
	if picker.cursor >= listPickerVisible {
		start = picker.cursor - listPickerVisible + 1
	}
	end := min(start+listPickerVisible, len(picker.items))
	lines := []string{terminalChrome().PaneLabel(picker.title, true), ""}
	style := terminalChrome()
	for i := start; i < end; i++ {
		lines = append(lines, listRow(style, picker.items[i], "", width, i == picker.cursor))
	}
	return lines
}

func (d *providersDialog) deleteCustom() {
	def := d.cur()
	if def.Builtin {
		d.status = "built-in providers can't be deleted"
		return
	}
	if err := d.s.Registry.Delete(d.ctx, def.Name); err != nil {
		d.status = "delete: " + err.Error()
		return
	}
	d.status = def.Name + " deleted"
	d.refresh()
}

// detailLines renders the provider list for embedding in the settings
// surface's detail region (the add form / sign-in view replace it while
// active). It returns rows only — the surface owns the footer hint + the
// status toast, so the list never grows its own.
func (d *providersDialog) detailLines(width int) []string {
	if d.routeProtocol != nil {
		return d.routeProtocol.lines(width)
	}
	if d.routeCache != nil {
		return d.routeCache.lines(width)
	}
	if d.modelPicker != nil {
		return d.modelPickerLines(width)
	}
	if d.adding {
		if d.gatewayForm() {
			ed := d.addEds[0]
			lines := []string{palette.Assistant.On("LiteLLM gateway root (workspace)"), ""}
			lines = append(lines, hardWrap(string(ed.value[:ed.cursor])+"▏"+string(ed.value[ed.cursor:]), width)...)
			return append(lines, "", "Use a trusted root URL, without /v1. Blank resets to default.",
				"Restart to apply. Your existing LiteLLM key will be sent to this gateway.")
		}
		return d.addFormLines()
	}
	if d.oauthBusy {
		return d.signInLines(width)
	}
	lines := make([]string, 0, len(d.defs)+2)
	style := terminalChrome()
	for i, def := range d.defs {
		if i == d.cursor && d.editing {
			bullets := strings.Repeat("•", len(d.editor.value))
			lines = append(lines, listRow(style, pad(def.Name, 16)+"  key: "+bullets+palette.Primary.On("▏"), "", width, true))
			continue
		}
		lines = append(lines, listRow(style, pad(def.Name, 16), d.tags(def), width, i == d.cursor))
	}
	// "+ new provider" entry at the bottom of the list.
	lines = append(lines, listRow(style, pad("+ new provider…", 16), "", width, d.cursor == len(d.defs)))
	return lines
}

// signInLines is the focused view shown while an OAuth sign-in awaits the
// browser callback: the full URL hard-wrapped so a long link stays visible
// (it's also on the clipboard) rather than truncated off-screen.
func (d *providersDialog) signInLines(width int) []string {
	lines := []string{
		palette.Assistant.On("signing in — your browser should open."),
		palette.Muted.On("if not, the url is on your clipboard, or type it from:"),
		"",
	}
	for _, ln := range hardWrap(d.oauthURL, width) {
		lines = append(lines, palette.Subtle.On(ln))
	}
	return lines
}

// hardWrap breaks s into width-rune chunks. Unlike wrapText it splits within
// a "word", so a URL (no spaces) wraps instead of overflowing/truncating.
func hardWrap(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	r := []rune(s)
	out := make([]string, 0, len(r)/width+1)
	for i := 0; i < len(r); i += width {
		out = append(out, string(r[i:min(i+width, len(r))]))
	}
	return out
}

func (d *providersDialog) addFormLines() []string {
	lines := make([]string, 0, len(d.addEds)+3)
	title := "add custom provider (openai-compatible)"
	if d.editOrig != "" {
		title = "edit custom provider (openai-compatible)"
	}
	lines = append(lines, palette.Assistant.On(title), "")
	for i := range d.addEds {
		label := pad(providerAddLabels[i], 15)
		val := d.addEds[i].text()
		if i == d.addIdx {
			val = string(d.addEds[i].value[:d.addEds[i].cursor]) +
				palette.Primary.On("▏") + string(d.addEds[i].value[d.addEds[i].cursor:])
			label = palette.Primary.On(label)
		} else {
			label = palette.Subtle.On(label)
		}
		lines = append(lines, label+val)
	}
	lines = append(lines, "",
		palette.Subtle.On("  reasoning: inline (default) · field (thinking models: Moonshot/Kimi) · strip"),
		palette.Subtle.On("  context window: tokens, blank = auto (Kimi K2.x 262144 · moonshot-v1-128k 131072)"),
		palette.Subtle.On("  price /M: USD per 1M tokens as in/out, blank = unmetered (e.g. 0.6/2.5)"))
	return lines
}

// draw renders the panel as a standalone full-screen utility (used when pushed
// directly, e.g. in tests). Inline use goes through detailLines + the host's
// footer; standalone re-appends the footer hint so the surface reads on its own.
func (d *providersDialog) draw(scr uv.Screen, area uv.Rectangle) {
	l, ok := drawUtilitySplitPane(scr, area, 26)
	if !ok {
		return
	}
	left := overlayTopBar("providers", []string{"registry", "oauth", "custom"}, 0, d.summary(), l.Context.Dx())
	drawOverlayContext(scr, l, left, palette.Border)
	drawLine(scr, uv.Rect(l.Nav.Min.X, l.Nav.Min.Y, l.Nav.Dx(), 1), palette.Muted.On(" providers · built-in and custom"))
	drawLine(scr, uv.Rect(l.Nav.Min.X, l.Nav.Min.Y+1, l.Nav.Dx(), 1), palette.Border.On(strings.Repeat("─", l.Nav.Dx())))
	lines := d.detailLines(l.Nav.Dx())
	navY := l.Nav.Min.Y + min(2, l.Nav.Dy())
	navH := max(0, l.Nav.Dy()-2)
	selectedLine := min(d.cursor, max(0, len(lines)-1))
	if d.modelPicker != nil || d.adding || d.oauthBusy {
		selectedLine = 0
	}
	start, end := windowAroundCursor(selectedLine, len(lines), navH)
	for i := start; i < end; i++ {
		drawLine(scr, uv.Rect(l.Nav.Min.X, navY+i-start, l.Nav.Dx(), 1), ansi.Truncate(lines[i], l.Nav.Dx(), ""))
	}
	detail := []string{
		sectionHead("selection", l.Detail.Dx()),
		palette.Muted.On("manage provider credentials, active provider, and custom openai-compatible definitions"),
		"",
	}
	switch {
	case d.oauthBusy:
		detail = append(detail, d.signInLines(l.Detail.Dx())...)
	case d.adding:
		detail = append(detail, d.addFormLines()...)
	case d.cursor < len(d.defs):
		def := d.cur()
		detail = append(detail,
			palette.Subtle.On("name ")+palette.Muted.On(def.Name),
			palette.Subtle.On("status ")+d.tags(def),
		)
		if def.BaseURL != "" {
			detail = append(detail, palette.Subtle.On("base url ")+palette.Muted.On(def.BaseURL))
		}
		if def.DefaultModel != "" {
			detail = append(detail, palette.Subtle.On("default model ")+palette.Muted.On(def.DefaultModel))
		}
	default:
		detail = append(detail, palette.Muted.On("create a new custom provider definition"))
	}
	for i, line := range detail {
		if i >= l.Detail.Dy() {
			break
		}
		drawLine(scr, uv.Rect(l.Detail.Min.X, l.Detail.Min.Y+i, l.Detail.Dx(), 1), ansi.Truncate(line, l.Detail.Dx(), ""))
	}
	footer := d.footerHint()
	if l.Footer.Dx() < 60 && d.modelPicker == nil && !d.editing && !d.adding && !d.oauthBusy {
		if d.cur().Name == backends.NameClaudeCode.String() {
			footer = keyLegend(keyHint{"enter", "runs `claude setup-token`"}, keyHint{"esc", "back"})
		} else {
			footer = keyLegend(keyHint{"↑↓", "move"}, keyHint{"enter", "use"}, keyHint{"esc", "back"})
		}
	}
	drawPaneRow(scr, l.Footer, palette.Subtle.On(" "+footer), "")
}

// tags renders the per-provider status badges (active / origin / credential)
// from the shared word-badge vocabulary.
func (d *providersDialog) tags(def backends.ProviderDefinition) string {
	if def.Builtin && def.AdapterType == backends.AdapterTypes.LITELLM && !def.Enabled {
		return "disabled · e to edit gateway"
	}
	return providerBadges(
		def.Name == d.active,
		!def.Builtin,
		isOAuthProvider(def.Name),
		d.hasKey[def.Name],
		def.UsesAPIKey(),
	)
}
