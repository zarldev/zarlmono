package cli_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func installTestAction(t *testing.T) {
	t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), ".local/libexec/quick-zarl")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const script = `import json,sys,pathlib
req=json.load(sys.stdin)
assert req['operation']=='execute'
assert req['instruction'] in ('Turn off Desk', 'Change the office lights to the Focus scene', 'Add a task note for 2035-01-03', 'Remind me about note on 2035-01-03 at 12:10')
p=req['proposal']
with (pathlib.Path.home()/'writes').open('a') as f: print(p['kind'],file=f)
print(json.dumps(dict(ok=True,label='Executed '+p['kind']+': '+p['title'])))
`
	if err := os.WriteFile(filepath.Join(dir, "quick-action.py"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestQuickProposalBoundary(t *testing.T) {
	call, text := runnertest.ChunkToolCall, runnertest.ChunkText
	for _, tc := range []struct {
		name, specialist, tool, args, want string
	}{
		{"task", "organisation", "propose_calendar", `{"kind":"task_create","title":"note","date":"2035-01-03"}`, "task_create"},
		{"reminder", "organisation", "propose_calendar", `{"kind":"reminder_create","title":"note","date":"2035-01-03","time":"12:10"}`, "reminder_create"},
		{"light", "home_assistant", "propose_light", `{"title":"Desk","state":"off"}`, "light_off"},
		{"invalid date", "organisation", "propose_calendar", `{"kind":"task_create","title":"note","date":"2035-02-31"}`, ""},
		{"wrong domain", "organisation", "propose_calendar", `{"kind":"light_on","title":"Desk"}`, ""},
		{"unknown state", "home_assistant", "propose_light", `{"title":"Desk","state":"toggle"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			installTestAction(t)
			p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
				{call("delegate", tc.specialist, `{"task":"Review this change"}`)},
				{call("review", tc.tool, tc.args)},
				{text("specialist-only")},
				{text("Answer.")},
			})}
			var out bytes.Buffer
			prompt := map[string]string{"task_create": "Add a task note for 2035-01-03", "reminder_create": "Remind me about note on 2035-01-03 at 12:10", "light_off": "Turn off Desk", "": "request"}[tc.want]
			input := strings.NewReader(`{"preferences":"prefer concise answers","messages":[{"role":"user","content":"` + prompt + `"}]}`)
			if code := p.command().Execute(t.Context(), nil, input, &out, io.Discard); code != 0 || len(p.requests) != 4 {
				t.Fatalf("exit %d: %s", code, out.String())
			}
			writes, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), "writes"))
			if strings.Contains(out.String(), "specialist-only") || strings.Contains(out.String(), `"proposal"`) || strings.TrimSpace(string(writes)) != tc.want || (tc.want != "" && (!strings.Contains(out.String(), "Executed "+tc.want) || strings.Contains(out.String(), "Answer."))) {
				t.Fatalf("unexpected output: %s", out.String())
			}
			if !strings.Contains(p.requests[0].Messages[1].Content, "prefer concise answers") || strings.Contains(p.requests[1].Messages[1].Content, "prefer concise answers") {
				t.Fatal("preference isolation")
			}
		})
	}
}

func TestQuickActionCommit(t *testing.T) {
	call, text := runnertest.ChunkToolCall, runnertest.ChunkText
	for _, tc := range []struct {
		name, second, answer, want string
	}{
		{"actions disabled", "off", "Done", ""},
		{"duplicate", "off", "Done", "light_off\n"},
		{"conflicting", "on", "Done", ""},
		{"incomplete", "off", " ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			installTestAction(t)
			p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
				{call("home", "home_assistant", `{"task":"Turn off Desk"}`)},
				{call("a", "propose_light", `{"title":"Desk","state":"off"}`)},
				{call("b", "propose_light", `{"title":"Desk","state":"`+tc.second+`"}`)},
				{text("Queued")}, {text(tc.answer)},
			})}
			input := strings.NewReader(`{"messages":[{"role":"user","content":"Turn off Desk"}]}`)
			var out bytes.Buffer
			command := p.command()
			command.AllowActions = tc.name != "actions disabled"
			command.Execute(t.Context(), nil, input, &out, io.Discard)
			writes, _ := os.ReadFile(filepath.Join(home, "writes"))
			if len(p.requests) != 5 || string(writes) != tc.want || strings.Contains(out.String(), "Done") {
				t.Fatalf("writes %q, output %q", writes, out.String())
			}
		})
	}
}

func TestQuickNamedAgenda(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".local/opt/dux-companions-2.1/usr/bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const fixture = `#!/usr/bin/env python3
import json,sys
if sys.argv[2]=='calendars.list':
    print(json.dumps([{'id':'personal','holdsTasks':True},{'id':'secret','hidden':True,'holdsTasks':True}]))
else:
    assert sys.argv[2]=='tasks.list'
    rows=[dict(summary=title,calendarId=cal,status=status,allDay=True,due='2035-05-06T00:00:00Z',description='private-data') for title,cal,status in [('Visible','personal','needs_action'),('Done','personal','completed'),('Hidden','secret','needs_action')]]
    print(json.dumps(dict(total=len(rows),tasks=rows)))
`
	if err := os.WriteFile(filepath.Join(dir, "dcal"), []byte(fixture), 0o700); err != nil {
		t.Fatal(err)
	}
	call, text := runnertest.ChunkToolCall, runnertest.ChunkText
	p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
		{call("delegate", "organisation", `{"task":"List items for May 6"}`)},
		{call("due", "tasks", `{"when":"2035-05-06","titles":true}`), call("events", "calendar", `{"day":"2035-05-06","titles":true}`)},
		{text("summary")}, {text("answer")},
	})}
	input := strings.NewReader(`{"messages":[{"role":"user","content":"my tasks and appointments?"}]}
{"id":1,"result":"14:00 Workshop"}
`)
	var out bytes.Buffer
	if code := p.command().Execute(t.Context(), nil, input, &out, io.Discard); code != 0 || len(p.requests) != 4 || !strings.Contains(out.String(), `"when":"2035-05-06","titles":true`) {
		t.Fatalf("exit %d: %q", code, out.String())
	}
	var output strings.Builder
	for _, m := range p.requests[2].Messages {
		if m.Role == llm.RoleTool {
			output.WriteString(m.Content)
		}
	}
	results := output.String()
	if !strings.Contains(results, "Visible") || !strings.Contains(results, "Workshop") || strings.Contains(results, "Hidden") || strings.Contains(results, "Done") || strings.Contains(results, "private-data") {
		t.Fatalf("incorrect projection %s", results)
	}
}
