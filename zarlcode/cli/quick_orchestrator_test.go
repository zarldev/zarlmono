package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/cli"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type delegationProvider struct {
	client   *runnertest.Client
	requests []llm.CompletionRequest
}

func (*delegationProvider) Name() string { return "fixture" }

func (p *delegationProvider) Complete(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
	p.requests = append(p.requests, req)
	return p.client.Complete(ctx, req)
}

func (p *delegationProvider) command() cli.QuickAskCommand {
	return cli.QuickAskCommand{AllowActions: true, Build: func(context.Context) (llm.Provider, error) { return p, nil }}
}

func TestQuickAskDelegates(t *testing.T) {
	homeFixture(t)
	bin := filepath.Join(os.Getenv("HOME"), ".local/opt/dux-companions-2.1/usr/bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	const calendar = `#!/usr/bin/env python3
import datetime, json, sys
if sys.argv[1:] == ['ipc', 'calendars.list', '--json']:
    print(json.dumps([dict(id='local', holdsTasks=True), dict(id='hidden', hidden=True, holdsTasks=True)]))
else:
    assert sys.argv[1:] == ['ipc', 'tasks.list', 'includeCompleted=false', 'limit=500', '--json']
    today = datetime.date.today()
    def task(days, calendar='local', status='needs_action'):
        return dict(due=str(today+datetime.timedelta(days=days))+'T00:00:00Z', allDay=True,
                    calendarId=calendar, summary='private-title', status=status)
    print(json.dumps(dict(total=5, tasks=[task(1),task(1,'hidden'),task(1,status='completed'),task(1,status='cancelled'),task(2)])))
`
	if err := os.WriteFile(filepath.Join(bin, "dcal"), []byte(calendar), 0o700); err != nil {
		t.Fatal(err)
	}
	call, text := runnertest.ChunkToolCall, runnertest.ChunkText
	p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
		{call("one", "home_assistant", `{"task":"Kitchen lights?"}`), call("two", "organisation", `{"task":"Check tomorrow's schedule and rain"}`)},
		{call("lights", "home_status", `{"category":"light","name":"kitchen","state":"on"}`)},
		{text("home finding")},
		{call("forecast", "weather", `{"when":"tomorrow"}`), call("diary", "calendar", `{"day":"tomorrow"}`), call("due", "tasks", `{"when":"tomorrow"}`)},
		{text("organisation finding")},
		{text("One light. "), text("Bring a coat.")},
	})}
	input := `{"messages":[{"role":"user","content":"prior-private"},{"role":"assistant","content":"hello"},{"role":"user","content":"Check my lights and plans."}]}
{"id":1,"result":"rain"}
{"id":2,"result":"14:00"}
`
	var out, diag bytes.Buffer
	if code := p.command().Execute(t.Context(), nil, strings.NewReader(input), &out, &diag); code != 0 || len(p.requests) != 6 {
		t.Fatalf("exit %d, %d requests, %q %q", code, len(p.requests), out.String(), diag.String())
	}
	root := p.requests[0].Messages[0]
	if root.Role != llm.RoleSystem || !strings.Contains(root.Content, "desktop PC in the office") || !strings.Contains(root.Content, "without a disclaimer") {
		t.Fatal("missing office context or information-only response guidance")
	}
	for i, req := range p.requests {
		want := []string{"home_assistant", "homelab", "organisation"}
		switch i {
		case 1, 2:
			want = []string{"home_discover", "home_history", "home_scenes", "home_status", "propose_light"}
		case 3, 4:
			want = []string{"battery", "calendar", "local_time", "propose_calendar", "tasks", "weather"}
		}
		var names []string
		for _, tool := range req.Tools {
			names = append(names, tool.Function.Name)
		}
		slices.Sort(names)
		if !slices.Equal(names, want) {
			t.Fatalf("step %d: tools %v", i, names)
		}
		var content strings.Builder
		for _, msg := range req.Messages {
			content.WriteString(msg.Content)
		}
		body := content.String()
		if i > 0 && i < 5 && strings.Contains(body, "prior-private") {
			t.Fatal("child inherited private history")
		}
		if strings.Contains(body, "private-title") {
			t.Fatal("task title leaked into model context")
		}
		tomorrow := time.Now().AddDate(0, 0, 1).Format(time.DateOnly)
		if i == 4 && !strings.Contains(body, `"pending_tasks_by_local_due_date_or_time":{"`+tomorrow+`":1}`) {
			t.Fatal("expected only the one pending visible task due tomorrow")
		}
		if i == 4 && (!strings.Contains(body, "rain") || !strings.Contains(body, "14:00")) {
			t.Fatal("missing desktop results")
		}
		if i == 5 && (!strings.Contains(body, "home finding") || !strings.Contains(body, "organisation finding") || strings.Contains(body, "Kitchen lamp")) {
			t.Fatal("parent must see summaries, not raw readings")
		}
	}
	if strings.Contains(out.String(), "finding") || !strings.HasSuffix(out.String(), "\"One light. \"\n\"Bring a coat.\"\n") {
		t.Fatalf("stream: %q", out.String())
	}
}

func TestQuickAskProposesWorkWithoutRunningIt(t *testing.T) {
	p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
		{runnertest.ChunkToolCall("work", "start_work", `{}`)},
		{runnertest.ChunkText("Ready.")},
	})}
	var out bytes.Buffer
	input := strings.NewReader(`{"messages":[{"role":"user","content":"Fix the test"}]}`)
	if code := p.command().Execute(t.Context(), nil, input, &out, io.Discard); code != 0 || out.String() != "\"Ready.\"\n{\"work\":true}\n" {
		t.Fatalf("exit %d: %q", code, out.String())
	}
}

func TestQuickAskCancelDesktopRead(t *testing.T) {
	p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
		{runnertest.ChunkToolCall("org", "organisation", `{"task":"Battery?"}`)},
		{runnertest.ChunkToolCall("charge", "battery", `{}`)},
	})}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer writer.Close()
	defer reader.Close()
	finished := make(chan int, 1)
	go func() { finished <- p.command().Execute(ctx, nil, reader, cancelOnRead{cancel}, io.Discard) }()
	if _, err := io.WriteString(writer, "{\"messages\":[{\"role\":\"user\",\"content\":\"battery?\"}]}\n"); err != nil {
		t.Fatal(err)
	}
	if code := <-finished; code == 0 || ctx.Err() != context.Canceled {
		t.Fatalf("exit %d: %v", code, ctx.Err())
	}
}

type cancelOnRead struct{ cancel context.CancelFunc }

func (w cancelOnRead) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(`"read":"battery"`)) {
		w.cancel()
	}
	return len(b), nil
}
