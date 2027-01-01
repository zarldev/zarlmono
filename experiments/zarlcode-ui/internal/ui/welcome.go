package ui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/db"
)

// OpenDesktop owns the same workspace store used by the terminal client. The
// credential service and LiveRunner are not created merely to list sessions.
func OpenDesktop(launch session.Launch, font string, skip bool) (*window.View, error) {
	return OpenDesktopWithShutdown(launch, font, skip, nil)
}

// OpenDesktopWithShutdown connects persisted sessions to a native close gate.
func OpenDesktopWithShutdown(launch session.Launch, font string, skip bool, gate *ShutdownGate) (*window.View, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := db.Open(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("open session store: %w", err)
	}
	plat, err := platform.New()
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("initialize desktop platform: %w", err)
	}
	launch.Platform = plat
	launch.Store = store
	launch.VaultDir, err = db.DefaultDir()
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("resolve vault directory: %w", err)
	}
	model, err := session.NextModel(ctx, store, launch.Root)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	path := ""
	if dir, err := os.UserConfigDir(); err == nil {
		path = filepath.Join(dir, "zarlcode-desktop", "skip-launcher")
	}
	v, err := newSessions(launch, model, font, path, skip, gate)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	closeView := v.Close
	v.Close = func() { closeView(); _ = store.Close() }
	return v, nil
}

type resumeResult struct {
	conversation conversation
	err          error
}

// The UI owns the queue. Only one saved session is handed to a worker at
// a time, so closing the window only has to cancel and drain one restore.
type resumeBatch struct {
	rows, failed []pickerTarget
	next, first  int
	hint         string
}

type startPage struct {
	sessionPicker
	shown, work, skip, enabled *f.Property[bool]
	prompt, notice             *f.Property[string]
	recent                     []db.SessionRecord
	unknown                    []bool
	list                       *f.VirtualList
	batch                      resumeBatch
	result                     chan resumeResult
	cancel                     context.CancelFunc
	path                       string
}

func newStart(path string) startPage {
	return startPage{path: path, shown: f.NewProperty(false), work: f.NewProperty(true), skip: f.NewProperty(false), enabled: f.NewProperty(true), prompt: f.NewProperty(""), notice: f.NewProperty("")}
}
func (c *chats) initStart(u *f.UI, skip bool) {
	p := &c.startPage
	if p.path != "" {
		data, _ := os.ReadFile(p.path)
		p.skip.Set(string(data) == "1")
	}
	if c.launch.Store != nil && !skip && !p.skip.Get() {
		c.welcome(u, true)
	}
}
func (c *chats) welcome(u *f.UI, open bool) {
	p := &c.startPage
	if p.result != nil {
		return
	}
	u.Blur()
	p.setChecked(nil)
	p.shown.Set(open)
	p.work.Set(!open)
	if !open {
		if c.preview.shown.Get() {
			c.syncInspector()
		}
		u.Post(func() { u.FocusWidget("draft") })
		return
	}
	p.notice.Set("")
	if c.launch.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		rows, err := c.launch.Store.ListSessionSummaries(ctx, c.launch.Root)
		p.recent = c.latestSessions(ctx, rows)
		c.recoverFileCounts(ctx)
		cancel()
		if err != nil {
			p.notice.Set("Recent sessions unavailable")
		}
	} else {
		p.notice.Set("This window uses in-memory sessions.")
	}
	p.query.Set("")
	p.runningOnly.Set(false)
	p.attentionOnly.Set(false)
	p.unreadOnly.Set(false)
	p.expanded = false
	p.expandLabel.Set("View all")
	p.list.Select(-1)
	c.refreshPicker()
	target := "start-prompt"
	if len(c.open) > 1 || c.items[c.current].thread.Len() > 0 || c.items[c.current].named {
		target = "session-search"
	}
	u.Post(func() { u.FocusWidget(target) })
}

// Resuming creates a new record on the first follow-up. A matching title
// only narrows the search: never hide independent conversations or forks.
func (c *chats) latestSessions(ctx context.Context, rows []db.SessionRecord) []db.SessionRecord {
	groups := make(map[string][]int)
	for i, row := range rows {
		if row.HasTranscript && row.Label != "" {
			groups[row.Label] = append(groups[row.Label], i)
		}
	}
	superseded := make(map[string]bool)
	for _, group := range groups {
		if len(group) < 2 || ctx.Err() != nil {
			continue
		}
		histories := make([][]db.TranscriptEntry, len(group))
		for j, i := range group {
			if ctx.Err() != nil {
				break
			}
			stored, err := c.launch.Store.GetSessionTranscript(ctx, rows[i].ID)
			if err == nil && stored.FormatVersion == db.SessionTranscriptFormatVersion {
				histories[j] = stored.Entries
			}
		}
		for j, i := range group {
			row, source := rows[i], histories[j]
			if row.HasDraft || row.Pinned || len(source) == 0 {
				continue
			}
			for _, other := range histories {
				if len(other) > len(source) && slices.EqualFunc(source, other[:len(source)], sameTranscriptEntry) {
					superseded[row.ID] = true
					break
				}
			}
		}
	}
	return slices.DeleteFunc(rows, func(row db.SessionRecord) bool { return superseded[row.ID] })
}

func sameTranscriptEntry(a, b db.TranscriptEntry) bool {
	return a.EntryID == b.EntryID && a.ParentID == b.ParentID && a.TurnID == b.TurnID &&
		a.Sequence == b.Sequence && a.Kind == b.Kind && a.Revision == b.Revision && bytes.Equal(a.PayloadJSON, b.PayloadJSON)
}

// Legacy desktop rows could omit counts. Read at most a small visible prefix;
// failed or unavailable history stays unknown, never masquerading as zero.
func (c *chats) recoverFileCounts(ctx context.Context) {
	p := &c.startPage
	p.unknown = make([]bool, len(p.recent))
	const maxFallback = 12
	fallbacks := 0
	for i := range p.recent {
		row := &p.recent[i]
		if row.ChangedFileCount != 0 {
			continue
		}
		p.unknown[i] = true
		for _, n := range c.open {
			item := &c.items[n]
			if !item.thread.Busy() && (item.thread.SavedID() == row.ID || (item.sourceID == row.ID && item.thread.SavedID() == "")) {
				row.ChangedFileCount = item.thread.FileCount()
				p.unknown[i] = false
				break
			}
		}
		if !p.unknown[i] || fallbacks >= maxFallback || ctx.Err() != nil {
			continue
		}
		fallbacks++
		stored, err := c.launch.Store.GetSessionTranscript(ctx, row.ID)
		if err != nil || stored.FormatVersion != db.SessionTranscriptFormatVersion {
			continue
		}
		records := make([]transcript.Record, len(stored.Entries))
		for j, entry := range stored.Entries {
			records[j] = transcript.Record{Sequence: entry.Sequence, ID: entry.EntryID, ParentID: entry.ParentID,
				TurnID: entry.TurnID, Kind: entry.Kind, Revision: entry.Revision, Payload: entry.PayloadJSON}
		}
		thread, err := transcript.InspectRecords(stored.Revision, records)
		if err != nil {
			continue
		}
		paths := make(map[string]struct{})
		for _, entry := range thread.Entries() {
			if entry.Kind == transcript.EntryKinds.ENTRYDIFF && entry.Payload.Path != "" {
				paths[entry.Payload.Path] = struct{}{}
			}
		}
		row.ChangedFileCount = len(paths)
		p.unknown[i] = false
	}
}

func (p *startPage) fileLabel(i int) string {
	if p.unknown[i] {
		return "? files"
	}
	return fmt.Sprintf("%d files", p.recent[i].ChangedFileCount)
}

func (p *startPage) savePreference(skip bool) {
	p.skip.Set(skip)
	if p.path == "" {
		return
	}
	value := "0"
	if skip {
		value = "1"
	}
	if os.MkdirAll(filepath.Dir(p.path), 0700) != nil || os.WriteFile(p.path, []byte(value), 0600) != nil {
		p.notice.Set("Launch preference not saved")
	}
}
func (c *chats) beginPrompt(u *f.UI) {
	p := &c.startPage
	if p.result != nil {
		return
	}
	prompt := p.prompt.Get()
	c.welcome(u, false)
	if c.needsWorkspaceChoice() {
		// A workspace choice is asynchronous. Do not submit to the old
		// session while the user is deciding where this prompt belongs.
		c.openWorkspacesWithDraft(u, prompt)
		return
	}
	if c.items[c.current].thread.Len() != 0 || c.items[c.current].named || c.draft.Get() != "" || c.items[c.current].images.active() {
		c.addConversation(u, c.items[c.current].binding, "")
	}
	if strings.TrimSpace(prompt) != "" && c.start(prompt) {
		p.prompt.Set("")
	}
}

func (c *chats) openChoices(u *f.UI, rows []pickerTarget) {
	p := &c.startPage
	if p.result != nil || len(rows) == 0 {
		return
	}
	p.batch = resumeBatch{rows: rows, first: -1}
	p.enabled.Set(false)
	p.canOpen.Set(false)
	c.advanceResume(u)
}

func (c *chats) openSlot(id string) int {
	for _, slot := range c.open {
		if c.items[slot].recordID() == id {
			return slot
		}
	}
	return -1
}

func (c *chats) advanceResume(u *f.UI) {
	p := &c.startPage
	b := &p.batch
	for b.next < len(b.rows) {
		target := b.rows[b.next]
		slot := target.slot
		if slot < 0 {
			row := p.recent[target.record]
			slot = c.openSlot(row.ID)
			if slot < 0 {
				p.notice.Set(fmt.Sprintf("Opening session %d of %d…", b.next+1, len(b.rows)))
				c.resume(row)
				return
			}
		}
		if b.first < 0 {
			b.first = slot
		}
		b.next++
	}
	first := b.first
	p.enabled.Set(true)
	if len(b.failed) > 0 {
		p.notice.Set(fmt.Sprintf("%d of %d not opened · %s", len(b.failed), len(b.rows), b.hint))
		p.setChecked(b.failed)
		p.batch = resumeBatch{}
		c.refreshPicker()
		return
	}
	// Only a live target selected via the attention filter opens evidence.
	// Keep the first checked session active even when other checks are hidden.
	attention := p.attentionOnly.Get() && b.rows[0].slot == first && c.items[first].needsAttention()
	p.batch = resumeBatch{}
	c.welcome(u, false)
	if attention {
		c.openAttention(first)
	} else {
		c.choose(u, first)
	}
}

func (c *chats) resume(row db.SessionRecord) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	result := make(chan resumeResult, 1)
	c.startPage.result, c.startPage.cancel = result, cancel
	binding := c.items[c.current].binding
	launch := c.currentLaunch()
	go func() {
		thread, draft, err := session.Resume(ctx, launch, row.ID)
		result <- resumeResult{conversation: conversation{binding: binding, thread: thread, title: recentTitle(row), draft: draft, sourceID: row.ID}, err: err}
	}()
}

func (c *chats) pollResume(u *f.UI) bool {
	p := &c.startPage
	select {
	case res := <-p.result:
		p.cancel()
		p.result = nil
		if c.recovery.loading {
			c.acceptRecovered(u, res)
			return true
		}
		b := &p.batch
		// A background turn may have finished saving during the restore.
		slot := c.openSlot(res.conversation.sourceID)
		switch {
		case slot >= 0:
			res.conversation.thread.Close()
		case res.err != nil:
			b.failed = append(b.failed, b.rows[b.next])
			b.hint = session.ResumeHint(res.err)
		default:
			slot = c.addRestored(u, res.conversation)
		}
		if b.first < 0 {
			b.first = slot
		}
		b.next++
		c.advanceResume(u)
		return true
	default:
		return false
	}
}

func (c *chats) addRestored(u *f.UI, restored conversation) int {
	old := c.current
	item := &c.items[old]
	replace := len(c.open) == 1 && item.sourceID == "" && item.thread.Len() == 0 && !item.named && c.draft.Get() == "" && !item.thread.Busy() && !item.images.active() && !c.terminalInUse(old)
	slot := c.insertTab(restored, replace)
	if replace {
		c.choose(u, slot)
		c.items[old].thread.Close()
		c.items[old] = conversation{}
	}
	return slot
}

func (p *startPage) close() {
	if p.result != nil {
		p.cancel()
		res := <-p.result
		res.conversation.thread.Close()
		p.result = nil
	}
}
func recentTitle(row db.SessionRecord) string {
	title := strings.Join(strings.Fields(ansi.Strip(row.Label)), " ")
	if title == "" {
		return "Untitled session"
	}
	return title
}
func (c *chats) startView(u *f.UI) f.Element {
	p := &c.startPage
	p.query, p.counts, p.root = f.NewProperty(""), f.NewProperty(""), f.NewProperty("")
	p.runningOnly, p.attentionOnly, p.unreadOnly = f.NewProperty(false), f.NewProperty(false), f.NewProperty(false)
	p.canRename, p.hasSessions = f.NewProperty(false), f.NewProperty(false)
	p.openLabel, p.canOpen = f.NewProperty("Open selected"), f.NewProperty(false)
	p.selectionHint = f.NewProperty("")
	p.canExpand, p.expandLabel = f.NewProperty(false), f.NewProperty("View all")
	list := c.pickerList(u)
	content := f.FlexColumn(
		f.FlexColumn(
			f.Textarea().ID("start-prompt").AccessibleName("New session prompt").Placeholder("Message…").BindValue(p.prompt).Fluid().Height(f.TextPx(52)).NoShrink(),
			f.FlexRow(
				chromeText("", muted).BindText(c.model).FontSize(metaSize).MinWidth(f.Px(0)).Grow(1),
				iconAction("skip", "Back to conversation · Esc", lucide.ArrowLeft, func() { c.welcome(u, false) }).BindEnabled(p.enabled),
				f.Button("New session").ID("start-new").WithTooltip("Start a new session · Ctrl+Enter").BindEnabled(p.enabled).OnClick(func() { c.beginPrompt(u) }),
			).Align(f.AlignCenter).Gap(spaceSM).NoShrink(),
		).Gap(spaceSM).Padding(0, 0, spaceLG, 0).NoShrink(),
		f.FlexRow(
			f.Input().ID("session-search").Icon("search").AccessibleName("Search sessions").Placeholder("Search sessions").
				BindValue(p.query).OnChange(func(q string) { p.query.Set(q); p.list.Select(-1); c.refreshPicker() }).Width(f.TextPx(300)).MinWidth(f.Px(0)),
			c.pickerFilters(),
			iconAction("picker-rename", "Rename session", lucide.Pencil, func() {
				if i := p.list.Selected(); p.result == nil && i >= 0 && i < len(p.choices) && p.choices[i].slot >= 0 {
					c.renameSlot(u, p.choices[i].slot)
				}
			}).BindVisible(p.canRename),
			space(),
			f.Button("View all").ID("picker-expand").Small().Variant(f.Ghost).BindText(p.expandLabel).
				BindVisible(p.canExpand).BindEnabled(p.enabled).OnClick(func() {
				p.expanded = !p.expanded
				if p.expanded {
					p.expandLabel.Set("Show less")
				} else {
					p.expandLabel.Set("View all")
				}
				c.refreshPicker()
			}),
		).Gap(spaceSM).Align(f.AlignCenter).NoShrink().BindVisible(p.hasSessions),
		list,
		f.FlexRow(
			chromeText("", amber).ID("start-status").BindText(p.notice).FontSize(metaSize).MinWidth(f.Px(0)),
			chromeText("", muted).ID("selection-hint").BindText(p.selectionHint).FontSize(metaSize).MinWidth(f.Px(0)).Grow(1),
			f.Button("Clear").ID("picker-clear").Variant(f.Ghost).BindVisible(p.canOpen).OnClick(func() {
				p.setChecked(nil)
				p.list.Select(-1)
				c.refreshPicker()
			}),
			f.Button("Open selected").ID("picker-open").BindText(p.openLabel).BindVisible(p.canOpen).OnClick(func() { c.openChoices(u, p.checked) }),
		).Align(f.AlignCenter).Gap(spaceSM).NoShrink(),
	).Width(f.Percent(100)).MaxWidth(f.TextPx(920)).AlignSelf(f.AlignCenter).Grow(1).Basis(f.Px(0)).Gap(spaceSM).Padding(0, spaceLG, spaceLG)
	return f.FlexColumn(
		c.welcomeHeader(u), rule(),
		welcomeBrand(),
		content,
	).ID("start-page").BindVisible(p.shown).Grow(1).Basis(f.Px(0))
}

func (c *chats) updateTarget(ctx context.Context) {
	model, err := session.NextModel(ctx, c.launch.Store, c.launch.Root)
	if err != nil {
		c.model.Set("target unavailable")
	} else {
		c.model.Set(model)
	}
	c.syncModel()
}

func (c *chats) syncModel() {
	c.activeModel.Set(c.items[c.current].thread.ModelLabel(c.model.Get()))
}
