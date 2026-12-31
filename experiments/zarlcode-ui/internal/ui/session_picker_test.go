package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestNameCommandAndSessionPicker(t *testing.T) {
	model := sessionModel{inputs: make(chan []llm.Message, 4)}
	launch := sessionLaunch(t, model)
	s := openScreen(t, launch)
	s.click("skip")
	u := s.v.UI
	send := func(text string) {
		t.Helper()
		s.click("draft")
		u.TextInput(text)
		s.frames(2)
		s.click("send")
		s.wait()
	}
	send("/name  API   cleanup")
	if s.text("title") != "API cleanup" || s.text("draft") != "" || len(model.inputs) != 0 {
		t.Fatal("rename was not local", s.accessible())
	}
	send("First real message")
	if s.text("title") != "API cleanup" || len(model.inputs) != 1 {
		t.Fatal("first send replaced a manual name", s.accessible())
	}
	send("/name")
	if !u.Visible("rename-dialog") || u.Focused() != "session-name" {
		t.Fatal("missing rename editor", s.accessible())
	}
	u.TextInput("New title")
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if s.text("title") != "New title" || u.Visible("rename-dialog") {
		t.Fatal("name not applied", s.accessible())
	}
	s.click("new")
	send("/name Unsent notes")
	s.click("draft")
	u.TextInput("preserve this draft")
	s.frames(2)
	pressCommandKey(t, s, f.KeyF2, f.Modifiers{})
	u.TextInput(strings.Repeat("界", 73))
	s.click("rename-save")
	if !u.Visible("rename-dialog") || !strings.Contains(s.text("rename-notice"), "72") {
		t.Fatal("accepted an overlong name", s.accessible())
	}
	s.click("rename-cancel")
	if s.text("title") != "Unsent notes" || s.text("draft") != "preserve this draft" {
		t.Fatal("cancel lost draft or title")
	}
	pressCommandKey(t, s, f.KeyO, f.Modifiers{Control: true})
	if got := s.accessible(); !strings.Contains(got, "2 open") || strings.Count(got, "New title") != 1 || !strings.Contains(got, "Unsent notes") {
		t.Fatal("open and saved records not deduplicated", got)
	}
	s.click("session-search")
	u.TextInput("NEW TITLE")
	s.frames(3)
	if strings.Contains(s.accessible(), "Unsent notes") {
		t.Fatal("search did not filter", s.accessible())
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if s.text("title") != "New title" || s.text("session-count") != "02" || len(model.inputs) != 1 {
		t.Fatal("switch started another runner", s.accessible())
	}
	s.click("close-session")
	s.click("home")
	clickNamedRow(t, s, "New title")
	s.wait()
	if s.text("title") != "New title" || len(model.inputs) != 1 {
		t.Fatal("saved name missing on resume", s.accessible())
	}
	clickNamedRow(t, s, "Unsent notes")
	if s.text("draft") != "preserve this draft" {
		t.Fatal("draft lost switching through launcher")
	}
}

func TestPickerRenamesRunningSession(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 3)}
	launch := sessionLaunch(t, p)
	s := openScreen(t, launch)
	s.click("skip")
	first := p.start(t, s, "first job")
	s.click("new")
	second := p.start(t, s, "second job")
	s.click("home")
	s.click("running-only")
	if !strings.Contains(s.text("session-totals"), "2 running") {
		t.Fatal("missing live counts", s.accessible())
	}
	s.click("session-search")
	s.v.UI.TextInput("first")
	s.frames(2)
	s.click("picker-rename")
	s.v.UI.TextInput("first · parser")
	s.click("rename-save")
	if got := s.accessible(); !strings.Contains(got, "first · parser") || strings.Contains(got, "second job") {
		t.Fatal("rename targeted the wrong tab", got)
	}
	first.output <- "finished one"
	close(first.output)
	waitForFrame(t, s, func() bool { return s.text("session-totals") == "No matching sessions" })
	s.click("skip")
	if s.text("title") != "second job" || !s.v.UI.Visible("stop") {
		t.Fatal("picker interrupted current conversation", s.accessible())
	}
	second.output <- "finished two"
	close(second.output)
	s.wait()
	rows, err := launch.Store.ListSessionSummaries(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]bool{}
	for _, row := range rows {
		labels[row.Label] = true
	}
	if len(rows) != 2 || !labels["first · parser"] || !labels["second job"] || len(p.requests) != 0 {
		t.Fatalf("unexpected saved labels: %v", labels)
	}
}

func TestPickerOpensCheckedSessions(t *testing.T) {
	model := sessionModel{inputs: make(chan []llm.Message, 6)}
	launch := sessionLaunch(t, model)
	for _, prompt := range []string{"Investigate parser", "Review interface"} {
		s := openScreen(t, launch)
		s.click("start-prompt")
		s.v.UI.TextInput(prompt)
		s.frames(2)
		s.click("start-new")
		s.wait()
	}
	rows, err := launch.Store.ListSessionSummaries(t.Context(), launch.Root)
	if err != nil || len(rows) != 2 {
		t.Fatalf("saved %d sessions: %v", len(rows), err)
	}
	t.Run("mouse and keyboard across filters", func(t *testing.T) {
		s := openScreen(t, launch)
		u := s.v.UI
		b, _ := u.Bounds("recent")
		u.PointerDown(b.X+b.W-28, b.Y+26)
		u.PointerUp(b.X+b.W-28, b.Y+26)
		s.frames(3)
		if s.text("picker-open") != "Open 1 session" || !strings.Contains(s.accessible(), ", checked") {
			t.Fatal("checkbox did not select the first session", s.accessible())
		}
		for _, id := range []string{"needs-attention", "unread-results"} {
			s.click(id)
			if s.text("session-totals") != "No matching sessions" || s.text("picker-open") != "Open 1 session" || !strings.Contains(s.text("selection-hint"), "1 selected outside this filter") {
				t.Fatal("live filter included saved history or dropped its check", s.accessible())
			}
			s.click(id)
		}
		s.click("session-search")
		u.TextInput(rows[1].Label)
		s.frames(3)
		pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
		pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
		if s.text("picker-open") != "Open 2 sessions" || !strings.Contains(s.text("selection-hint"), "1 selected outside this filter") {
			t.Fatal("filter lost checked sessions", s.accessible())
		}
		s.capture("desktop-multi-select")
		pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
		s.wait()
		if u.Visible("start-page") || s.text("session-count") != "02" || s.text("title") != rows[0].Label {
			t.Fatal("expected two tabs with the first checked active", s.accessible())
		}
		clickNamedRow(t, s, rows[1].Label)
		if s.text("title") != rows[1].Label {
			t.Fatal("second tab did not restore", s.accessible())
		}
		s.click("draft")
		u.TextInput("do not submit")
		s.frames(2)
		s.click("home")
		if u.Visible("picker-open") || u.Visible("picker-clear") || strings.Contains(s.accessible(), ", checked") {
			t.Fatal("stale selection on reopen")
		}
		pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
		pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
		s.click("picker-clear")
		if u.Visible("picker-open") || u.Visible("picker-clear") || strings.Contains(s.accessible(), ", checked") {
			t.Fatal("clear retained selection", s.accessible())
		}
		s.click("session-search")
		for range 2 {
			pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
			pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
		}
		s.click("picker-open")
		s.wait()
		if s.text("session-count") != "02" || s.text("title") != rows[0].Label {
			t.Fatal("expected existing sessions to be reused", s.accessible())
		}
		clickNamedRow(t, s, rows[1].Label)
		if s.text("draft") != "do not submit" || len(model.inputs) != 2 {
			t.Fatal("batch open lost a draft or started a new turn")
		}
	})
	t.Run("unavailable first record", func(t *testing.T) {
		s := openScreen(t, launch)
		s.v.UI.ReducedMotion = true
		s.frames(2)
		if s.v.NextUpdate() >= 0 {
			t.Fatal("reduced motion kept the launcher awake")
		}
		if err := launch.Store.DeleteSession(t.Context(), rows[0].ID); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
			pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
		}
		s.click("picker-open")
		s.wait()
		if !s.v.UI.Visible("start-page") || !strings.Contains(s.text("start-status"), "1 of 2 not opened") || s.text("picker-open") != "Open 1 session" {
			t.Fatal("expected just the failed record to remain checked", s.accessible())
		}
		s.click("skip")
		if s.text("title") != rows[1].Label || s.text("session-count") != "01" {
			t.Fatal("later restore was lost", s.accessible())
		}
	})
}

func TestWelcomeFillsWindow(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, sessionModel{}))
	u := s.v.UI
	page, _ := u.Bounds("start-page")
	if u.Visible("recent") || u.Visible("session-search") || u.Visible("session-totals") {
		t.Fatal("empty workspace still shows session browsing controls")
	}
	if button, _ := u.Bounds("start-new"); button.Y+button.H > page.H/2 {
		t.Fatalf("empty list pushed new session to the bottom: %v", button)
	}
	// A long history must not move the primary action or flood the launcher.
	button, _ := u.Bounds("start-new")
	s.click("skip")
	for i := range 14 {
		s.click("new")
		if i == 2 || i == 13 {
			name := "Older notes"
			if i == 13 {
				name = "Current work"
			}
			s.click("draft")
			u.TextInput("/name " + name)
			pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
		}
	}
	s.click("home")
	if s.text("session-totals") != "15 open" || s.text("selection-hint") != "" {
		t.Fatalf("unexpected idle labels: %q, %q", s.text("session-totals"), s.text("selection-hint"))
	}
	list, _ := u.Bounds("recent")
	start, _ := u.Bounds("start-new")
	search, _ := u.Bounds("session-search")
	prompt, _ := u.Bounds("start-prompt")
	if page.W != 1280 || list.X != prompt.X || list.W != prompt.W || list.W > 920 || list.W < 800 || list.H != 150 ||
		start.Y != button.Y || search.Y < start.Y+start.H+16 || search.W >= prompt.W/2 {
		t.Fatalf("unexpected launch layout: page %v, list %v, prompt %v, start %v, search %v", page, list, prompt, start, search)
	}
	if got := s.accessible(); !strings.Contains(got, "Current work") || strings.Contains(got, "Older notes") || !u.Visible("picker-expand") {
		t.Fatal("expected a preview including the active session", got)
	}
	if wordmark, _ := u.Bounds("welcome-wordmark"); wordmark.H < 45 || wordmark.Y+wordmark.H > prompt.Y || s.text("welcome-wordmark") != "Zarlcode" {
		t.Fatal("missing prominent wordmark above the prompt", wordmark)
	}
	s.capture("desktop-welcome-preview")
	s.click("picker-expand")
	if full, _ := u.Bounds("recent"); full.H < page.H/2 || full.Y+full.H > page.H || s.text("picker-expand") != "Show less" {
		t.Fatal("expanded list should use the available window", full)
	}
	s.click("session-search")
	for range 4 {
		pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
	}
	pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
	for range 3 {
		pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
		pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
	}
	s.click("picker-expand")
	if got := s.accessible(); s.text("picker-open") != "Open 4 sessions" || s.text("selection-hint") != "" ||
		!strings.Contains(got, "Older notes") || !strings.Contains(got, "Current work") || strings.Count(got, ", checked") != 4 {
		t.Fatal("collapse should retain every checked session plus the active one", got)
	}
	s.capture("desktop-welcome-checked")
	s.click("session-search")
	u.TextInput("Older notes")
	s.frames(3)
	if got := s.accessible(); !strings.Contains(got, "Older notes") || !strings.Contains(got, ", checked") || u.Visible("picker-expand") {
		t.Fatal("search did not reach the checked session outside the preview", got)
	}
	s.click("picker-open")
	if s.text("title") != "Older notes" {
		t.Fatal("opened the wrong session", s.text("title"))
	}
	s.click("home")
	if list, _ := u.Bounds("recent"); list.H != 150 || s.text("picker-expand") != "View all" {
		t.Fatal("reopening did not return to the preview", list)
	}
}

func TestWelcomeCompactLayout(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, sessionModel{}))
	u := s.v.UI
	u.ReducedMotion = true
	if u.Visible("picker-open") || u.Visible("picker-clear") {
		t.Fatal("bulk controls shown without a selection")
	}
	s.click("skip")
	s.click("draft")
	u.TextInput("Draft for compact layout")
	s.frames(2)
	s.click("home")
	if list, _ := u.Bounds("recent"); list.H < 45 || list.H > 55 {
		t.Fatalf("expected a single compact session row, got %v", list)
	}
	pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
	pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
	if err := s.v.Layout(640, 540); err != nil {
		t.Fatal(err)
	}
	s.v.Update()
	u.Flush()
	if err := u.Layout(f.Rect{W: 640, H: 540}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"welcome-wordmark", "session-search", "running-only", "needs-attention", "unread-results", "recent", "session-totals", "picker-open", "start-prompt", "start-new"} {
		b, ok := u.Bounds(id)
		if !ok || !u.Visible(id) || b.W < 40 || b.H < 10 || b.X < 0 || b.X+b.W > 640 || b.Y < 0 || b.Y+b.H > 540 {
			t.Errorf("%s outside compact launcher: %v", id, b)
		}
	}
	u.DrawViewport(s.r, f.Rect{W: 640, H: 540})
}

func TestCheckedRunningSessionSurvivesResort(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 3)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	first := p.start(t, s, "first job")
	s.click("new")
	second := p.start(t, s, "second job")
	s.click("home")
	pressCommandKey(t, s, f.KeyDown, f.Modifiers{})
	pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
	first.output <- "finished one"
	close(first.output)
	waitForFrame(t, s, func() bool { return strings.Contains(s.text("session-totals"), "1 running") })
	clickNamedRow(t, s, "second job")
	if s.text("picker-open") != "Open 2 sessions" {
		t.Fatal("checks moved with list positions", s.accessible())
	}
	s.click("picker-open")
	if s.text("title") != "first job" || s.text("session-count") != "02" {
		t.Fatal("first checked session was not focused", s.accessible())
	}
	clickNamedRow(t, s, "second job")
	if !s.v.UI.Visible("stop") || len(p.requests) != 0 {
		t.Fatal("running session interrupted or restarted", s.accessible())
	}
	second.output <- "finished two"
	close(second.output)
	s.wait()
}

func TestPickerUnreadResultsUpdateWhileOpen(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 2)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	first := p.start(t, s, "Background report")
	s.click("new")
	second := p.start(t, s, "Other work")
	s.click("home")
	u := s.v.UI
	u.FocusWidget("unread-results")
	pressCommandKey(t, s, f.KeySpace, f.Modifiers{})
	if s.text("session-totals") != "No matching sessions" {
		t.Fatal("running sessions appeared as unread results", s.accessible())
	}
	s.click("session-search")
	u.TextInput("background")
	first.output <- "report delivered"
	close(first.output)
	waitForFrame(t, s, func() bool { return strings.Contains(s.accessible(), "Background report,") })
	if strings.Contains(s.accessible(), "Other work,") || s.text("session-search") != "background" {
		t.Fatal("live refresh cleared search or included another session", s.accessible())
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if u.Visible("start-page") || s.text("title") != "Background report" || !strings.Contains(s.accessible(), "report delivered") {
		t.Fatal("Enter did not open the unread result", s.accessible())
	}
	s.click("home")
	s.click("unread-results")
	if s.text("session-totals") != "No matching sessions" {
		t.Fatal("viewed results remained unread", s.accessible())
	}
	close(second.output)
}

func TestPickerAttentionOpensFailureEvidence(t *testing.T) {
	launch := sessionLaunch(t, sessionModel{})
	launch.Prepare = func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error) {
		return nil, engine.TargetUpdate{}, errors.New("fixture preparation error")
	}
	s := openScreen(t, launch)
	s.click("skip")
	s.click("draft")
	u := s.v.UI
	u.TextInput("Inspect failed request")
	s.click("send")
	waitForFrame(t, s, func() bool { return u.Visible("retry") })
	s.click("new")
	s.click("draft")
	u.TextInput("ordinary notes")
	s.click("home")
	s.click("needs-attention")
	if got := s.accessible(); !strings.Contains(got, "Inspect failed request,") || strings.Contains(got, "Current · Draft") {
		t.Fatal("attention filter did not isolate the failure", got)
	}
	clickNamedRow(t, s, "Inspect failed request,")
	if u.Visible("start-page") || s.text("title") != "Inspect failed request" || !u.Visible("retry") || u.Focused() != "retry" {
		t.Fatal("attention activation did not open evidence after dismissing the picker", s.accessible(), u.Focused())
	}
	s.click("home")
	clickNamedRow(t, s, "Inspect failed request,")
	if u.Focused() != "draft" {
		t.Fatal("ordinary activation routed to failure evidence", s.accessible(), u.Focused())
	}
}
