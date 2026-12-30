package session_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/catalog"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestDiscoverProfiles(t *testing.T) {
	user := isolateCatalogHome(t)
	root := t.TempDir()
	writeCatalogProfile(t, user, "config/agents/override.md", "zeta", "User agent description", "")
	writeCatalogProfile(t, root, "agents/override.md", "zeta", "Workspace agent description", "provider: fixture\nmodel: sample-v1\nmode: verify\nmax_iterations: 12\nthinking: true\ntool_output_format: json\nworkspace: /never-display-workspace\n")
	writeCatalogProfile(t, user, "skills/alpha/SKILL.md", "alpha", "User skill description", "")
	writeCatalogProfile(t, root, "skills/zeta/SKILL.md", "zeta", "Workspace skill description", "")
	writeCatalogProfile(t, root, "agents/broken.md", "private-rejected-agent", "Broken", "mode: private-invalid-mode\n")
	writeCatalogProfile(t, root, "skills/broken/SKILL.md", "private-rejected-skill", "", "")
	writeCatalogProfile(t, root, "hooks/ignored.md", "private-hook", "Not a profile", "event: invalid\n")

	rows, diagnostics := session.DiscoverProfiles(t.Context(), root)
	if diagnostics != 2 {
		t.Errorf("diagnostics = %d, want one per malformed profile and none for the hook", diagnostics)
	}
	want := []capability.Descriptor{
		{ID: "profile.skill.alpha", Kind: capability.KindSkill, Title: "alpha", Description: "User skill description", Source: "Profile"},
		{ID: "profile.agent.zeta", Kind: capability.KindAgent, Title: "zeta", Description: "Workspace agent description", Source: "Profile", Agent: capability.AgentProfile{Provider: "fixture", Model: "sample-v1", Mode: "verify", MaxIterations: 12, ThinkingRequested: true, ToolOutputFormat: "json", WorkspaceDeclared: true}},
		{ID: "profile.skill.zeta", Kind: capability.KindSkill, Title: "zeta", Description: "Workspace skill description", Source: "Profile"},
	}
	if !slices.EqualFunc(rows, want, equalCapability) {
		t.Fatalf("profiles = %+v, want %+v", rows, want)
	}
}

func TestDiscoverProfilesSafeDisplay(t *testing.T) {
	isolateCatalogHome(t)
	root := t.TempDir()
	name := "token=demo-private-name \x1b\u202eReviewer"
	description := "Bearer demo-private-value\nDescribe\twith \u2028separator. " + strings.Repeat("界", 250)
	writeCatalogProfile(t, root, "agents/display.md", name, description, "provider: \"Bearer demo-private-routing\"\nmodel: \"sample\\u202emodel\"\n")
	writeCatalogProfile(t, root, "skills/long/SKILL.md", strings.Repeat("名", 120), "Long title", "")
	writeCatalogProfile(t, root, "agents/path.md", "/never-display/profile.md", "Path-like title", "")

	rows, diagnostics := session.DiscoverProfiles(t.Context(), root)
	if len(rows) != 2 || diagnostics != 0 {
		t.Fatalf("got %d rows and %d diagnostics, want 2 rows and no diagnostics", len(rows), diagnostics)
	}
	agent, skill := rows[0], rows[1]
	if !strings.Contains(agent.Title, `[REDACTED]`) || !strings.Contains(agent.Title, `\u001b\u202eReviewer`) {
		t.Errorf("title should redact the token and escape terminal and bidi controls: %q", agent.Title)
	}
	if !strings.Contains(agent.Description, `[REDACTED]\u000aDescribe\u0009with \u2028separator.`) {
		t.Errorf("description should redact credentials and escape line and tab controls: %q", agent.Description)
	}
	for _, text := range []string{agent.Title, string(agent.ID), agent.Description, agent.Agent.Provider, agent.Agent.Model} {
		if strings.Contains(text, "demo-private-") || strings.ContainsFunc(text, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
		}) {
			t.Errorf("unsafe text reached profile display: %q", text)
		}
	}
	if got := agent.Description; len(got) > 512 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Errorf("description should be clipped at a valid UTF-8 boundary, got %q (%d bytes)", got, len(got))
	}
	if got := skill.Title; len(got) > 96 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Errorf("title should be clipped at a valid UTF-8 boundary, got %q (%d bytes)", got, len(got))
	}
}

func TestDiscoverProfilesSkipsUnavailableWorkspace(t *testing.T) {
	user := isolateCatalogHome(t)
	root := t.TempDir()
	writeCatalogProfile(t, user, "config/agents/user.md", "user-agent", "User profile", "")
	writeCatalogProfile(t, root, "agents/local.md", "workspace-agent", "Workspace profile", "")

	t.Run("empty root", func(t *testing.T) {
		if rows, diagnostics := session.DiscoverProfiles(t.Context(), ""); len(rows) != 0 || diagnostics != 0 {
			t.Fatalf("empty root returned %d rows and %d diagnostics", len(rows), diagnostics)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if rows, diagnostics := session.DiscoverProfiles(ctx, root); len(rows) != 0 || diagnostics != 2 {
			t.Fatalf("cancelled discovery returned %d rows and %d diagnostics, want no rows and one diagnostic per loader", len(rows), diagnostics)
		}
	})
}

func isolateCatalogHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func writeCatalogProfile(t *testing.T, root, path, name, description, extra string) {
	t.Helper()
	path = filepath.Join(root, ".zarlcode", filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := "---\nname: " + strconv.Quote(name) + "\ndescription: " + strconv.Quote(description) + "\n" + extra + "---\nprivate body, not display metadata\n"
	if err := os.WriteFile(path, []byte(definition), 0o600); err != nil {
		t.Fatal(err)
	}
}

func equalCapability(a, b capability.Descriptor) bool {
	return a.Agent == b.Agent && maps.Equal(a.Metadata, b.Metadata) && a.ID == b.ID && a.Kind == b.Kind && a.Title == b.Title && a.Description == b.Description && a.Source == b.Source && a.Version == b.Version && a.Permission == b.Permission && a.EnabledByDefault == b.EnabledByDefault
}

func TestDescribeCapabilities(t *testing.T) {
	roster := tools.Catalogue{
		Direct: []tools.ToolSpec{
			{Name: "program", Description: "Run a bounded program."},
			{Name: "read", Description: "Read a file directly."},
		},
		Nested: []tools.ToolSpec{
			{Name: "grep", Description: "Search file contents.", Manifest: tools.ReadManifest(tools.ToolKinds.FILESYSTEM)},
			{Name: "read", Description: "Read from a program.", Manifest: tools.ToolManifest{Exposure: tools.Exposure{Direct: true, Call: true}}},
		},
	}
	skills := []catalog.Skill{{Name: "read", Description: "Reading guide", Body: "skill body", Source: "/path/to/skill"}}
	agents := []catalog.Agent{{Name: "read", Description: "Reading specialist", Body: "agent body", Source: "/path/to/agent"}}
	want := []capability.Descriptor{
		{ID: "agent.read", Kind: capability.KindAgent, Title: "read", Description: "Reading specialist", Source: "zarlcode"},
		{ID: "skill.read", Kind: capability.KindSkill, Title: "read", Description: "Reading guide", Source: "zarlcode"},
		{ID: "tool.grep", Kind: capability.KindTool, Title: "grep", Description: "Search file contents.", Source: "zarlcode", Metadata: map[string]string{"program_call": "true", "program_batch": "true"}},
		{ID: "tool.program", Kind: capability.KindTool, Title: "program", Description: "Run a bounded program.", Source: "zarlcode", Metadata: map[string]string{"direct": "true"}},
		{ID: "tool.read", Kind: capability.KindTool, Title: "read", Description: "Read a file directly.", Source: "zarlcode", Metadata: map[string]string{"direct": "true", "program_call": "true"}},
	}
	got := session.DescribeCapabilities(roster, skills, agents)
	if !slices.EqualFunc(got, want, equalCapability) {
		t.Fatalf("capabilities = %+v, want %+v", got, want)
	}
	got[0] = capability.Descriptor{}
	delete(got[2].Metadata, "program_batch")
	if got := session.DescribeCapabilities(roster, skills, agents); !slices.EqualFunc(got, want, equalCapability) {
		t.Fatalf("caller mutation affected new capabilities: %+v", got)
	}
}
