package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/cli"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type homeProvider struct {
	requests  []llm.CompletionRequest
	childStep int
	mode      string
	seen      []string
}

func (*homeProvider) Name() string { return "fixture" }
func (p *homeProvider) Complete(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
	p.requests = append(p.requests, req)
	chunk := llm.CompletionChunk{}
	var parent, specialist bool
	for _, tool := range req.Tools {
		if tool.Function.Name == "home_assistant" {
			parent = true
		}
		if tool.Function.Name == "home_status" {
			specialist = true
		}
	}
	if specialist {
		if p.childStep == 0 {
			name, args := "home_status", `{"category":"light","name":"kitchen","state":"on"}`
			if p.mode == "history" {
				name, args = "home_discover", `{"category":"light","name":"kitchen"}`
			}
			if p.mode == "invalid" {
				name, args = "home_history", `{"ref":"light.kitchen"}`
			}
			if p.mode == "room" {
				name, args = "home_status", `{"category":"light","name":"Dining Room","state":"all"}`
			}
			if p.mode == "groups" || p.mode == "fallback" {
				name, args = "home_status", `{"category":"light","name":"","state":"all"}`
			}
			if p.mode == "discover-room" {
				name, args = "home_discover", `{"category":"light","name":"Dining Room"}`
			}
			if p.mode == "group-name" {
				name, args = "home_status", `{"category":"light","name":"All lights","state":"all"}`
			}
			chunk.ToolCalls = []llm.ToolCall{{ID: "child-1", Type: "function", Function: llm.ToolCallFunction{Name: name, Arguments: args}}}
		} else if p.mode == "history" && p.childStep == 1 {
			ref := ""
			for _, msg := range req.Messages {
				if msg.Role != llm.RoleTool {
					continue
				}
				var envelope struct {
					Entities []struct {
						Ref string `json:"ref"`
					} `json:"entities"`
				}
				if json.Unmarshal([]byte(msg.Content), &envelope) == nil && len(envelope.Entities) > 0 {
					ref = envelope.Entities[0].Ref
				}
			}
			if ref != "" {
				args, _ := json.Marshal(map[string]string{"ref": ref})
				chunk.ToolCalls = []llm.ToolCall{{ID: "child-2", Type: "function", Function: llm.ToolCallFunction{Name: "home_history", Arguments: string(args)}}}
			} else {
				chunk.Content = "No reference."
			}
		} else {
			chunk.Content = "Only one."
		}
		p.childStep++
	} else if parent {
		used := false
		for _, msg := range req.Messages {
			if msg.Role == llm.RoleTool {
				used = true
			}
		}
		if used {
			chunk.Content = "Only one."
		} else {
			chunk.ToolCalls = []llm.ToolCall{{ID: "parent-1", Type: "function", Function: llm.ToolCallFunction{Name: "home_assistant", Arguments: `{"task":"What happened with the kitchen lights?"}`}}}
		}
	} else {
		chunk.Content = "Only one."
	}
	return func(yield func(llm.CompletionChunk, error) bool) { yield(chunk, nil) }
}

func homeFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HA_TOKEN", "canary-secret")
	dir := filepath.Join(home, "src", "homeass")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const script = `#!/usr/bin/env python3
import json, os, pathlib, sys
root = pathlib.Path(__file__).parent
with (root/'calls').open('a') as f:
    f.write(json.dumps(sys.argv[1:])+'\n')
assert 'HA_TOKEN' not in os.environ
if sys.argv[1:] == ['get','/api/states']:
    print(json.dumps([{'entity_id':'light.kitchen','state':'on','attributes':{'friendly_name':'Kitchen lamp','token':'canary-secret'}},
                      {'entity_id':'camera.kitchen','state':'canary-secret'},
                      {'entity_id':'light.bedroom','state':'off'}]))
elif sys.argv[1:] == ['get','/api/history/period?filter_entity_id=light.kitchen&minimal_response']:
    print(json.dumps([[{'state':'off','last_changed':'2026-01-01T00:00:00Z','attributes':{'token':'canary-secret'}},
                       {'state':'on','last_changed':'2026-01-01T01:00:00Z'}]]))
else: sys.exit('canary-secret')
`
	if err := os.WriteFile(filepath.Join(dir, "ha"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestQuickAskHomeSpecialist(t *testing.T) {
	for _, mode := range []string{"status", "history"} {
		t.Run(mode, func(t *testing.T) {
			dir := homeFixture(t)
			p := &homeProvider{mode: mode}
			cmd := cli.QuickAskCommand{Build: func(context.Context) (llm.Provider, error) { return p, nil }}
			input := `{"messages":[{"role":"user","content":"What happened with the kitchen lights?"}]}`
			var output, diagnostic bytes.Buffer
			code := cmd.Execute(t.Context(), nil, strings.NewReader(input), &output, &diagnostic)
			if code != 0 {
				var trace []string
				for _, req := range p.requests {
					var names []string
					for _, tool := range req.Tools {
						names = append(names, tool.Function.Name)
					}
					trace = append(trace, strings.Join(names, ",")+"/"+strings.Join([]string{req.Messages[len(req.Messages)-1].Role, req.Messages[len(req.Messages)-1].Content}, ":"))
				}
				t.Fatalf("exit %d: %s; trace: %q; output: %q", code, diagnostic.String(), trace, output.String())
			}
			if strings.Contains(output.String()+diagnostic.String(), "canary-secret") {
				t.Fatal("secret exposed")
			}
			if !strings.Contains(output.String(), "Only one.") {
				t.Fatalf("missing answer: %q", output.String())
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(calls), `/api/states`) {
				t.Fatalf("missing lookup: %q", calls)
			}
			if mode == "history" && !strings.Contains(string(calls), `/api/history/period?filter_entity_id=light.kitchen&minimal_response`) {
				for _, req := range p.requests {
					for _, msg := range req.Messages {
						if msg.Role == llm.RoleTool {
							t.Logf("tool result %s", msg.Content)
						}
					}
				}
				t.Fatalf("missing safe history: %q", calls)
			}
			for _, req := range p.requests {
				for _, msg := range req.Messages {
					if msg.Role == llm.RoleTool && strings.Contains(msg.Content, "canary-secret") {
						t.Fatal("attribute or diagnostic leaked to model")
					}
				}
				for _, tool := range req.Tools {
					if tool.Function.Name == "service" || tool.Function.Name == "bash" {
						t.Fatal("unsafe tool exposed")
					}
				}
			}
		})
	}
}

func TestQuickAskHomeRejectsUnissuedReference(t *testing.T) {
	dir := homeFixture(t)
	p := &homeProvider{mode: "invalid"}
	cmd := cli.QuickAskCommand{Build: func(context.Context) (llm.Provider, error) { return p, nil }}
	var out, diagnostic bytes.Buffer
	input := `{"messages":[{"role":"user","content":"Kitchen history?"}]}`
	if code := cmd.Execute(t.Context(), nil, strings.NewReader(input), &out, &diagnostic); code != 0 {
		t.Fatalf("exit %d: %s", code, diagnostic.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(err) {
		t.Fatal("invalid reference invoked client")
	}
	for _, req := range p.requests {
		for _, msg := range req.Messages {
			if msg.Role == llm.RoleTool && strings.Contains(msg.Content, "light.kitchen") {
				t.Fatal("untrusted identifier leaked")
			}
		}
	}
}

// These client fixtures never contact HA; inventory is the canonical ha stdout shape.
func homeRoomFixture(t *testing.T, registry bool) string {
	t.Helper()
	dir := homeFixture(t)
	script := `#!/usr/bin/env python3
import json, os, pathlib, sys
root = pathlib.Path(__file__).parent
with (root/'calls').open('a') as f:
    f.write(json.dumps(sys.argv[1:])+'\n')
assert 'HA_TOKEN' not in os.environ
states = [
 {'entity_id':'sensor.other','state':'unknown','attributes':{'entity_id':'sensor.unrelated'}},
 {'entity_id':'light.kitchen','state':'on','attributes':{'friendly_name':'Counter','token':'canary-secret'}},
 {'entity_id':'light.pendant','state':'off','attributes':{'friendly_name':'Pendant'}},
 {'entity_id':'light.all','state':'on','attributes':{'friendly_name':'All lights','entity_id':['light.kitchen','light.nested']}},
 {'entity_id':'light.nested','state':'on','attributes':{'friendly_name':'Nested lights','entity_id':['light.pendant']}},
 {'entity_id':'light.overlap','state':'on','attributes':{'friendly_name':'Overlap','entity_id':['light.kitchen','light.pendant']}},
 {'entity_id':'light.partial','state':'on','attributes':{'friendly_name':'Partial aggregate','entity_id':['light.missing']}},
 {'entity_id':'light.cycle','state':'on','attributes':{'friendly_name':'Cyclic aggregate','entity_id':['light.cycle']}},
]
if sys.argv[1:] == ['get','/api/states']:
    print(json.dumps(states))
elif sys.argv[1:] == ['inventory']:
    `
	if registry {
		script += `print(json.dumps({'areas':[{'area_id':'dining','name':'Dining Room'},{'area_id':'kitchen','name':'Kitchen'}],
      'devices':[{'id':'device-1','area_id':'kitchen'},{'id':'device-2','area_id':'dining'}],
      'entities':[{'entity_id':'light.kitchen','area_id':'dining','device_id':'device-1'},
                  {'entity_id':'light.pendant','device_id':'device-2'}]}))
`
	} else {
		script += `sys.exit(1)
`
	}
	if err := os.WriteFile(filepath.Join(dir, "ha"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func homeProbe(t *testing.T, registry bool, mode string) (string, string) {
	t.Helper()
	dir := homeRoomFixture(t, registry)
	p := &homeProvider{mode: mode}
	cmd := cli.QuickAskCommand{Build: func(context.Context) (llm.Provider, error) { return p, nil }}
	var out, diagnostic bytes.Buffer
	input := `{"messages":[{"role":"user","content":"Check lights"}]}`
	if code := cmd.Execute(t.Context(), nil, strings.NewReader(input), &out, &diagnostic); code != 0 {
		t.Fatalf("exit %d: %s", code, diagnostic.String())
	}
	var result string
	for _, req := range p.requests {
		for _, msg := range req.Messages {
			if msg.Role == llm.RoleTool && (strings.Contains(msg.Content, `"readings"`) || strings.Contains(msg.Content, `"entities"`)) {
				result = msg.Content
			}
		}
	}
	if result == "" || strings.Contains(result+out.String()+diagnostic.String(), "canary-secret") {
		t.Fatalf("missing or unsafe result: %q", result)
	}
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return result, string(calls)
}

func TestQuickHomeRoomsAndGroups(t *testing.T) {
	result, calls := homeProbe(t, true, "room")
	if !strings.Contains(result, `"room":"Dining Room"`) || !strings.Contains(result, `"name":"Counter"`) || !strings.Contains(result, `"name":"Pendant"`) || !strings.Contains(result, `"matches":2`) {
		t.Fatalf("entity area override or device area missing: %s", result)
	}
	if !strings.Contains(calls, `["inventory"]`) {
		t.Fatalf("canonical inventory not read: %s", calls)
	}
	result, _ = homeProbe(t, true, "discover-room")
	if !strings.Contains(result, `"room":"Dining Room"`) || !strings.Contains(result, `"matches":2`) || strings.Contains(result, "light.kitchen") {
		t.Fatalf("discovery room matching or IDs: %s", result)
	}
	result, _ = homeProbe(t, true, "groups")
	for _, want := range []string{`"matches":2`, `"exact":false`, `"unresolved_groups":2`, `"unresolved_group":true`, `"name":"Partial aggregate"`, `"name":"Cyclic aggregate"`} {
		if !strings.Contains(result, want) {
			t.Fatalf("missing %s in %s", want, result)
		}
	}
	for _, duplicate := range []string{`"name":"All lights"`, `"name":"Nested lights"`, `"name":"Overlap"`} {
		if strings.Contains(result, duplicate) {
			t.Fatalf("resolved group counted: %s", result)
		}
	}
	result, _ = homeProbe(t, true, "group-name")
	if !strings.Contains(result, `"matches":2`) || !strings.Contains(result, `"name":"Pendant"`) || !strings.Contains(result, `"name":"Counter"`) || strings.Contains(result, `"name":"All lights"`) {
		t.Fatalf("nested group name should resolve to distinct members: %s", result)
	}
}

func TestQuickHomeRegistryUnavailable(t *testing.T) {
	result, calls := homeProbe(t, false, "fallback")
	if !strings.Contains(result, `"name":"Counter"`) || !strings.Contains(result, `"unresolved_groups":2`) || strings.Contains(result, `"room":`) {
		t.Fatalf("state/name fallback missing: %s", result)
	}
	if !strings.Contains(calls, `["inventory"]`) {
		t.Fatalf("inventory failure not exercised: %s", calls)
	}
}
