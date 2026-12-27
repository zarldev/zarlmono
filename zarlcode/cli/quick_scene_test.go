package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

const focusRequest = "Change the office lights to the Focus scene"

func TestQuickSceneHandoff(t *testing.T) {
	for _, question := range []string{focusRequest, "Test the office lights", "Activate Focus", "Change the thermostat", "Set the lights in here to work mode"} {
		t.Run(question, func(t *testing.T) {
			p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
				{runnertest.ChunkToolCall("denied", "start_work", `{}`)},
				{runnertest.ChunkText("No coding session.")},
			})}
			input, err := json.Marshal(map[string]any{"preferences": "work on my codebase", "messages": []llm.Message{
				{Role: llm.RoleUser, Content: "Fix a bug in the repo"}, {Role: llm.RoleAssistant, Content: "Done"}, {Role: llm.RoleUser, Content: question},
			}})
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			p.command().Execute(t.Context(), nil, bytes.NewReader(input), &out, io.Discard)
			if len(p.requests) == 0 || strings.Contains(out.String(), `"work":true`) {
				t.Fatalf("unexpected handoff: %s", out.String())
			}
			for _, req := range p.requests {
				for _, tool := range req.Tools {
					if tool.Function.Name == "start_work" {
						t.Fatal("coding tool offered for household request")
					}
				}
			}
		})
	}
}

func TestQuickOfficeFocus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	installTestAction(t)
	dir := filepath.Join(home, "src/homeass")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const fixture = `#!/usr/bin/env python3
import sys,json
if sys.argv[1:]==['get','/api/states']:
    print(json.dumps([dict(entity_id='scene.office_desk_work',state='unknown',attributes=dict(friendly_name='Office Focus',entity_id=['light.desk','light.strip'])),
                      dict(entity_id='scene.night',state='unknown',attributes=dict(friendly_name='Office Night',entity_id=['lock.door'])),
                      dict(entity_id='scene.unavailable',state='unavailable',attributes=dict(friendly_name='Office Empty',entity_id=['light.a']))]))
elif sys.argv[1:]==['inventory']:
    print(json.dumps(dict(areas=[dict(area_id='office',name='Office')],entities=[dict(entity_id='scene.office_desk_work',area_id='office')])))
else: sys.exit(1)
`
	if err := os.WriteFile(filepath.Join(dir, "ha"), []byte(fixture), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, room        string
		activate, propose bool
	}{
		{"Focus", "Office", true, true}, {"Office Focus", "office", true, true}, {"", "Office", false, false},
		{"Focus", "Bedroom", true, false}, {"Night", "Office", true, false}, {"Empty", "Office", true, false}, {"Foc", "Office", true, false},
	} {
		t.Run(tc.room+"/"+tc.name, func(t *testing.T) {
			args, err := json.Marshal(map[string]any{"name": tc.name, "room": tc.room, "activate": tc.activate})
			if err != nil {
				t.Fatal(err)
			}
			call, text := runnertest.ChunkToolCall, runnertest.ChunkText
			p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
				{call("home", "home_assistant", `{"task":"Office scene"}`)},
				{call("scene", "home_scenes", string(args))},
				{text("Scene lookup finished.")}, {text("Result.")},
			})}
			var out bytes.Buffer
			input := strings.NewReader(`{"messages":[{"role":"user","content":"` + focusRequest + `"}]}`)
			if code := p.command().Execute(t.Context(), nil, input, &out, io.Discard); code != 0 || len(p.requests) != 4 {
				t.Fatalf("code %d: %q", code, out.String())
			}
			if strings.Contains(out.String(), `"work":true`) || strings.Contains(out.String(), `"proposal"`) || strings.Contains(out.String(), "Executed scene_activate: Office Focus") != tc.propose {
				t.Fatalf("unexpected response %q", out.String())
			}
			if tc.propose && strings.Contains(out.String(), "Result.") {
				t.Fatal("model answer leaked instead of verified local result")
			}
			for _, msg := range p.requests[2].Messages {
				if msg.Role == llm.RoleTool && (strings.Contains(msg.Content, "office_desk_work") || strings.Contains(msg.Content, "Office Night") || strings.Contains(msg.Content, "Office Empty")) {
					t.Fatal("raw or unsafe scene in results")
				}
			}
		})
	}
}
