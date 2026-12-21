package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func labFixture(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "src", "homeass", "docs", "lab", "wiki")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	inventory := `{"assembled_on":"2026-10-23","service_record_policy":{"observed_on":"2026-10-22"},"hosts":[{"id":"mini","observed_hostname":"lab-mini","roles":["dns"],"services_observed_on":"2026-10-21","address":"CANARY-ADDRESS"}],"services":[{"id":"mini/pihole","host":"mini","project":"home","compose_service":"pihole","container":"pihole","image_reference":"CANARY-IMAGE","urls":["CANARY-URL"]},{"id":"mini/mqtt","host":"mini","project":"home","compose_service":"mqtt","container":"mqtt"}],"dependencies":[{"service":"mini/pihole","requires":"mini/mqtt","kind":"documented-topology","observed_on":"2026-10-20","configured_host":"CANARY-PRIVATE"}],"access":{"secret":"CANARY-SECRET"}}`
	network := `{"confirmed_on":"2026-10-23","latest_observation":{"observed_on":"2026-12-10","devices":["CANARY-DEVICE"]},"infrastructure":{"platform":"UniFi","controller_url":"CANARY-CONTROLLER"},"naming":{"status":"agreed-design-not-deployed","machine_theme":"Matrix characters","application_labels":"functional names","camera_labels":"location names","groups":[{"id":"home","purpose":"Home automation","dns_suffix":"CANARY-DOMAIN"}],"groups_imply_vlans_or_security_boundaries":false,"live_changes_applied":false,"proposed_assignments":["CANARY-ASSIGNMENT"]}}`
	for name, content := range map[string]string{"inventory.json": inventory, "network.json": network} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQuickLabWikiLookups(t *testing.T) {
	labFixture(t)
	for _, tt := range []struct{ name, tool, args, expect string }{
		{"service", "lab_service", `{"name":"pihole"}`, `"name":"mini/pihole"`},
		{"host alias", "lab_host", `{"name":"lab-mini"}`, `"services":["mini/pihole","mini/mqtt"]`},
		{"dependency", "lab_dependencies", `{"name":"mini/pihole"}`, `"requires":"mini/mqtt"`},
		{"platform", "lab_network_design", `{"topic":"platform"}`, `"platform":"UniFi"`},
		{"groups", "lab_network_design", `{"topic":"groups"}`, `"purpose":"Home automation"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
				{runnertest.ChunkToolCall("root", "homelab", `{"task":"Look up the documented lab."}`)},
				{runnertest.ChunkToolCall("child", tt.tool, tt.args)},
				{runnertest.ChunkText("Dated wiki finding.")},
				{runnertest.ChunkText("Dated answer.")},
			})}
			var out, diag bytes.Buffer
			if code := p.command().Execute(t.Context(), nil, strings.NewReader(`{"messages":[{"role":"user","content":"Lab inventory?"}]}`), &out, &diag); code != 0 {
				t.Fatalf("exit %d: %s", code, diag.String())
			}
			if len(p.requests) != 4 {
				t.Fatalf("requests: %d", len(p.requests))
			}
			var names []string
			for _, tool := range p.requests[1].Tools {
				names = append(names, tool.Function.Name)
			}
			slices.Sort(names)
			if !slices.Equal(names, []string{"lab_dependencies", "lab_host", "lab_network_design", "lab_service"}) {
				t.Fatalf("tools: %v", names)
			}
			var evidence strings.Builder
			for _, msg := range p.requests[2].Messages {
				if msg.Role == llm.RoleTool {
					evidence.WriteString(msg.Content)
				}
			}
			body := evidence.String()
			if !strings.Contains(body, tt.expect) || !strings.Contains(body, "No live check was performed") {
				t.Fatalf("missing dated lookup: %s", body)
			}
			for _, forbidden := range []string{"CANARY-ADDRESS", "CANARY-IMAGE", "CANARY-URL", "CANARY-PRIVATE", "CANARY-SECRET", "CANARY-CONTROLLER", "CANARY-DOMAIN", "CANARY-DEVICE", "CANARY-ASSIGNMENT"} {
				if strings.Contains(body, forbidden) {
					t.Fatalf("private field %s leaked", forbidden)
				}
			}
			if out.String() == "" {
				t.Fatal("missing answer")
			}
		})
	}
}

func TestQuickLabRejectsUnsafeLookups(t *testing.T) {
	labFixture(t)
	for _, tt := range []struct{ name, tool, args string }{
		{"path", "lab_service", `{"name":"../../.ssh/id_ed25519"}`},
		{"address", "lab_host", `{"name":"192.0.2.1"}`},
		{"unsupported design", "lab_network_design", `{"topic":"controller"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
				{runnertest.ChunkToolCall("root", "homelab", `{"task":"Documented lab?"}`)},
				{runnertest.ChunkToolCall("child", tt.tool, tt.args)},
				{runnertest.ChunkText("No matching wiki evidence.")},
				{runnertest.ChunkText("No evidence.")},
			})}
			var out, diag bytes.Buffer
			if code := p.command().Execute(t.Context(), nil, strings.NewReader(`{"messages":[{"role":"user","content":"Lab?"}]}`), &out, &diag); code != 0 {
				t.Fatalf("exit %d: %s", code, diag.String())
			}
			var body strings.Builder
			for _, msg := range p.requests[2].Messages {
				if msg.Role == llm.RoleTool {
					body.WriteString(msg.Content)
				}
			}
			if strings.Contains(body.String(), "CANARY-") || strings.Contains(body.String(), "mini/pihole") {
				t.Fatalf("unsafe lookup returned data: %s", body.String())
			}
		})
	}
}

func TestQuickLabMissingWiki(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := &delegationProvider{client: runnertest.NewClient([][]llm.CompletionChunk{
		{runnertest.ChunkToolCall("root", "homelab", `{"task":"Look up service."}`)},
		{runnertest.ChunkToolCall("child", "lab_service", `{"name":"pihole"}`)},
		{runnertest.ChunkText("Wiki unavailable.")},
		{runnertest.ChunkText("Unavailable.")},
	})}
	var out, diag bytes.Buffer
	if code := p.command().Execute(t.Context(), nil, strings.NewReader(`{"messages":[{"role":"user","content":"Lab?"}]}`), &out, &diag); code != 0 {
		t.Fatalf("exit %d: %s", code, diag.String())
	}
	for _, msg := range p.requests[2].Messages {
		if msg.Role == llm.RoleTool {
			var value any
			if json.Unmarshal([]byte(msg.Content), &value) == nil && strings.Contains(msg.Content, "mini/pihole") {
				t.Fatal("unexpected inventory")
			}
		}
	}
}
