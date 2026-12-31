package ui

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// Discovery reads existing session events, never probes ports or starts servers.
var localLink = regexp.MustCompile(`(?i)\bhttps?://(?:localhost|127\.0\.0\.1|\[::1\]):[0-9]{1,5}(?:/[^\s<>"'` + "`" + `]*)?`)

func previewURL(value string) string {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.Contains(value, `\`) {
		return ""
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
	default:
		return ""
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 {
		return ""
	}
	return u.String()
}

func suggestedPage(text string) string {
	for _, pair := range localLink.FindAllStringIndex(text, 8) {
		if pair[1] < len(text) && !strings.ContainsRune(" \n\t\r,.)]>'\"`", rune(text[pair[1]])) {
			continue
		}
		if page := previewURL(strings.TrimRight(text[pair[0]:pair[1]], ".,);]")); page != "" {
			return page
		}
	}
	return ""
}

type serverHint struct {
	tail session.ProcessTail
	page string
}

type processPreview struct{ id, page string }

type previewSource struct {
	address, suggested, process string
	processID                   string
	seen                        int
	tails                       map[string]serverHint
	next                        time.Time
	paused                      bool
	refreshAt                   time.Time
}

func (p *previewSource) discover(t *session.Thread, jobs []code.ProcessInfo) {
	for p.seen < t.Len() {
		who, msg := t.Message(p.seen)
		p.seen++
		switch who {
		case "diff":
			// Each recorded edit has its own message, even repeat edits of a path.
			p.refreshAt = time.Now().Add(400 * time.Millisecond)
		case "zarlcode":
			if page := suggestedPage(msg); page != "" {
				p.suggested = page
			}
		}
	}
	if len(jobs) == 0 {
		p.process, p.processID = "", ""
		p.tails = nil
		return
	}
	read := !time.Now().Before(p.next)
	if read {
		p.next = time.Now().Add(250 * time.Millisecond)
	}
	if p.tails == nil {
		p.tails = make(map[string]serverHint)
	}
	for id := range p.tails {
		if processIndex(jobs, id) < 0 {
			delete(p.tails, id)
		}
	}
	var newest time.Time
	p.process, p.processID = "", ""
	for _, job := range jobs {
		id := job.ID.String()
		if !job.Running {
			delete(p.tails, id)
			continue
		}
		hint, seen := p.tails[id]
		if hint.page == "" && (!seen || read) {
			text, _, _ := hint.tail.Read(t, id)
			hint.page = suggestedPage(text)
			if hint.page != "" {
				hint.tail = session.ProcessTail{}
			}
			p.tails[id] = hint
		}
		if hint.page != "" && (p.processID == "" || job.StartedAt.After(newest)) {
			p.process, p.processID = hint.page, id
			newest = job.StartedAt
		}
	}
}

func (p *previewSource) candidate() string {
	if p.address != "" {
		return p.address
	}
	if p.process != "" {
		return p.process
	}
	return p.suggested
}

type previewDock struct {
	shown                  *f.Property[bool]
	address, status, label *f.Property[string]
	toggle                 *f.Property[string]
	owner, generation      int
	loaded, sourceID       string
	offered                processPreview
	showLogs               *f.Property[bool]
}

func (c *chats) previewPane(u *f.UI) f.Element {
	p := &c.preview
	p.shown = f.NewProperty(false)
	p.address = f.NewProperty("")
	p.status = f.NewProperty("")
	p.label = f.NewProperty("Preview")
	p.toggle = f.NewProperty("pause")
	p.showLogs = f.NewProperty(false)
	p.owner = -1
	return f.FlexColumn(
		f.FlexRow(f.Input().ID("preview-url").AccessibleName("Local preview URL").Placeholder("http://localhost:port").Fluid().MinWidth(f.Px(0)).BindValue(p.address),
			f.Button("open").ID("preview-go").Small().OnClick(func() { c.openPage(u) }),
			f.Button("reload").ID("preview-reload").Small().Variant(f.Ghost).OnClick(func() { c.openPage(u) }),
		).Gap(4).NoShrink().Align(f.AlignCenter),
		f.FlexRow(
			label("", steel).ID("preview-state").BindText(p.status).Grow(1).MinWidth(f.Px(0)),
			f.Button("Logs").ID("preview-process-logs").Small().Variant(f.Ghost).
				Description("View logs from the process that supplied this address").BindVisible(p.showLogs).OnClick(c.previewProcessLogs),
			f.Button("pause").ID("preview-toggle").Small().Variant(f.Ghost).BindText(p.toggle).Description("Pause or resume automatic refresh after edits").OnClick(func() {
				source := &c.items[c.current].page
				source.paused = !source.paused
				if !source.paused && p.loaded != "" {
					p.status.Set("auto-refresh on")
				}
				c.syncInspector()
			}),
		).Gap(6).Align(f.AlignCenter).NoShrink(),
		f.FlexColumn().ID("preview-host").Grow(1).Basis(f.Px(0)).Background(f.Solid(carbon)),
	).ID("preview-pane").Gap(6).Grow(1).Basis(f.Px(0)).BindVisible(p.shown)
}

func (c *chats) openPage(u *f.UI) {
	p := &c.preview
	page := previewURL(p.address.Get())
	if page == "" {
		p.status.Set("use localhost or a loopback address with a port")
		return
	}
	u.Blur()
	s := &c.items[c.current]
	var id string
	switch {
	case page == p.offered.page && s.page.tails[p.offered.id].page == page:
		id = p.offered.id
	case page == p.loaded:
		id = p.sourceID
	}
	p.offered = processPreview{}
	if id == "" {
		s.page.address = page
	}
	s.page.refreshAt = time.Time{}
	p.address.Set(page)
	p.load(u, page, id)
	p.showLogs.Set(p.sourceID != "" && processIndex(s.thread.Processes(), p.sourceID) >= 0)
	if s.page.paused && p.loaded == page {
		p.status.Set("paused  ·  auto-refresh off")
	}
}

// A new native child resets browser history and the allowed top-level origin
// on reload or session change. No Wails service bridge is exposed to the page.
func (p *previewDock) load(u *f.UI, page, processID string) {
	p.generation++
	if p.loaded != "" {
		if err := u.RemoveTree("preview-web"); err != nil {
			p.status.Set("cannot close previous preview")
			return
		}
		p.loaded, p.sourceID = "", ""
	}
	if page == "" {
		p.status.Set("enter a local address or start a workspace server")
		return
	}
	generation := p.generation
	web := f.NewSystemWebView(f.SystemWebViewProps{URL: page, JavaScript: true, OnError: func(err error) {
		u.Post(func() {
			if p.generation == generation {
				p.status.Set("page unavailable · check the server and reload")
			}
		})
	}}).ID("preview-web").Grow(1).Basis(f.Px(0))
	if err := u.AddChildTree("preview-host", web); err != nil {
		p.status.Set("native preview unavailable")
		return
	}
	p.loaded, p.sourceID = page, processID
	p.status.Set("auto-refresh on")
}

func (c *chats) syncPreview(jobs []code.ProcessInfo) {
	u := c.inspector.ui
	p := &c.preview
	s := &c.items[c.current]
	s.page.discover(&s.thread, jobs)
	if p.owner != c.current {
		p.shown.Set(false)
		p.showLogs.Set(false)
		p.load(u, "", "")
		if p.loaded != "" {
			return // The previous native child must not be shown in this session.
		}
		p.offered = processPreview{}
		p.owner = c.current
		p.address.Set("")
	}
	candidate := s.page.candidate()
	if candidate != "" {
		p.label.Set("Preview ·")
	} else {
		p.label.Set("Preview")
	}
	open := s.tab == InspectorTabs.PREVIEW && c.inspector.visible.Get()
	p.shown.Set(open)
	p.showLogs.Set(open && p.sourceID != "" && processIndex(jobs, p.sourceID) >= 0)
	if !open {
		return
	}
	if s.page.paused {
		p.toggle.Set("resume")
		p.status.Set("paused  ·  auto-refresh off")
		return
	}
	p.toggle.Set("pause")
	if c.startPage.shown.Get() || c.settings.shown.Get() {
		return
	}
	if p.loaded == "" {
		if p.address.Get() != "" || u.Focused() == "preview-url" {
			return
		}
		if candidate == "" {
			p.status.Set("enter a local address or start a workspace server")
			return
		}
		p.address.Set(candidate)
		if s.page.address == "" && s.page.processID != "" {
			// Output is an address hint, not permission to navigate or evidence
			// the server is responding. Open it only on an explicit action.
			p.offered = processPreview{id: s.page.processID, page: candidate}
			p.status.Set("loopback address detected in process output · select open")
			return
		}
		p.load(u, candidate, "")
		s.page.refreshAt = time.Time{}
		return
	}
	if s.page.refreshAt.IsZero() {
		return
	}
	// Reuse the inspector's wakeup so a final edit still refreshes when the
	// agent is idle. A process poll may run first; it must not reset the delay.
	if time.Now().Before(s.page.refreshAt) {
		p.status.Set("refresh pending…")
		i := &c.inspector
		if !i.poll || s.page.refreshAt.Before(i.next) {
			i.poll = true
			i.next = s.page.refreshAt
		}
		return
	}
	// Keep the selected local address and composer focus, even when another
	// URL is mentioned in the reply or being typed into the address field.
	p.load(u, p.loaded, p.sourceID)
	p.showLogs.Set(p.sourceID != "" && processIndex(jobs, p.sourceID) >= 0)
	s.page.refreshAt = time.Time{}
}
