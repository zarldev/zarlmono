// Package preferences describes persisted settings available to the desktop UI.
package preferences

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

// Field describes one persisted preference. Choices is nil for free-form values;
// Catalog returns an independent snapshot, including independent choice slices.
type Field struct {
	Key, Section, Label, Help, Default string
	Choices                            []string
}

// Catalog returns the settings schema. Credential protection uses a separate
// database-wide migration rather than a generic preference update.
func Catalog() []Field {
	const (
		providers   = "providers"
		models      = "models & routing"
		response    = "response"
		context     = "context & limits"
		agents      = "agents"
		tools       = "tools & processes"
		guardrails  = "guardrails"
		web         = "web & browser"
		mcp         = "mcp servers"
		desktop     = "desktop"
		diagnostics = "diagnostics & updates"
	)
	onOff := []string{"on", "off"}
	route := prefs.ActiveModelTarget
	rows := []Field{
		{Key: prefs.KeyLiteLLMBaseURL, Section: providers, Label: "litellm url", Help: "HTTP(S) gateway root; no credentials, query or API path. Empty uses the provider default."},
		{Key: prefs.KeyProvider, Section: models, Label: "main provider", Help: "Changing this selects the provider’s default model and enables the shared target.", Default: prefs.DefaultProvider},
		{Key: prefs.KeyModel, Section: models, Label: "main model", Help: "Choose a catalog model or enter its exact ID. Editing this enables the shared target.", Default: prefs.DefaultModel},
		{Key: prefs.KeyMainPlanProvider, Section: models, Label: "plan provider", Help: "Provider on entering Plan mode; (active) inherits the main target.", Default: route},
		{Key: prefs.KeyMainPlanModel, Section: models, Label: "plan model", Help: "Model on entering Plan mode; (active) inherits the main target.", Default: route},
		{Key: prefs.KeyMainBuildProvider, Section: models, Label: "build provider", Help: "Provider on entering Build mode; (active) inherits the main target.", Default: route},
		{Key: prefs.KeyMainBuildModel, Section: models, Label: "build model", Help: "Model on entering Build mode; (active) inherits the main target.", Default: route},
		{Key: prefs.KeyTemperature, Section: response, Label: "temperature", Help: "Sampling temperature (0–1); empty leaves it to the provider."},
		{Key: prefs.KeyTextVerbosity, Section: response, Label: "text verbosity", Help: "Output detail for supported models; empty uses the provider default.", Choices: []string{"low", "medium", "high"}},
		{Key: prefs.KeyCodexEffort, Section: response, Label: "reasoning effort", Help: "OpenAI Codex reasoning effort; supported levels vary by model.", Default: prefs.DefaultCodexEffort, Choices: []string{"(auto)", "low", "medium", "high", "xhigh", "max"}},
		{Key: prefs.KeyServiceTier, Section: response, Label: "speed", Help: "Main agent speed; fast tiers may cost more and depend on account access.", Default: "(auto)", Choices: []string{"(auto)", "standard", "fast", "ultrafast"}},
		{Key: prefs.KeyReserveTokens, Section: context, Label: "reserve tokens", Help: "Context-window headroom reserved for compaction, in tokens.", Default: strconv.Itoa(prefs.DefaultReserveTokens)},
		{Key: prefs.KeyToolResultMaxKB, Section: context, Label: "tool result max kib", Help: "Tool output cap before truncation and spill, in KiB.", Default: strconv.Itoa(prefs.DefaultToolResultMaxKB)},
		{Key: prefs.KeyToolResultMaxLines, Section: context, Label: "tool result max lines", Help: "Tool output line cap before truncation and spill.", Default: strconv.Itoa(prefs.DefaultToolResultMaxLines)},
		{Key: prefs.KeyCompactionMode, Section: context, Label: "compaction mode", Help: "Auto compacts under context pressure; manual waits for a request.", Default: "auto", Choices: []string{"auto", "manual"}},
		{Key: prefs.KeyCompactEngine, Section: context, Label: "compaction engine", Help: "History condensation strategy; summary and executive use an LLM.", Default: "tiered", Choices: []string{"tiered", "structural", "summary", "executive", "handover"}},
		{Key: prefs.KeyCompactProvider, Section: context, Label: "compaction provider", Help: "LLM compaction provider; built-in route is openai-codex/gpt-6-sol.", Default: prefs.DefaultProvider},
		{Key: prefs.KeyCompactModel, Section: context, Label: "compaction model", Help: "LLM compaction model; (active) inherits the main model.", Default: "gpt-6-sol"},
		{Key: prefs.KeyMaxIterations, Section: context, Label: "max iterations", Help: "Main agent iterations per turn; maximum 1000.", Default: strconv.Itoa(prefs.DefaultMaxIterations)},
		{Key: prefs.KeyResponseTimeout, Section: context, Label: "response timeout seconds", Help: "Idle model stream timeout in seconds; 0 uses 600.", Default: strconv.Itoa(prefs.DefaultResponseTimeout)},
		{Key: prefs.KeyFanoutCap, Section: context, Label: "discovery fanout cap", Help: "Calls per discovery tool per task; 0 uses built-in limits, maximum 1000.", Default: strconv.Itoa(prefs.DefaultFanoutCap)},
		{Key: prefs.KeyAgent, Section: agents, Label: "agent preset", Help: "Named agent profile; default uses the built-in coding agent.", Default: "default"},
		{Key: prefs.KeySpawnEnabled, Section: agents, Label: "sub-agents", Help: "Expose delegation tools to the agent.", Default: prefs.DefaultSpawnEnabled, Choices: onOff},
		{Key: prefs.KeySpawnMaxIterations, Section: agents, Label: "child max iterations", Help: "Iterations per child; 0 inherits the parent limit, maximum 1000.", Default: strconv.Itoa(prefs.DefaultSpawnMaxIterations)},
		{Key: prefs.KeySpawnAwaitTimeout, Section: agents, Label: "child await seconds", Help: "Default agent_await wait in seconds.", Default: strconv.Itoa(prefs.DefaultSpawnAwaitTimeout)},
		{Key: prefs.KeySpawnAwaitMaxTimeout, Section: agents, Label: "child await max seconds", Help: "Maximum requested agent_await seconds; 0 removes the ceiling.", Default: strconv.Itoa(prefs.DefaultSpawnAwaitMaxTimeout)},
		{Key: prefs.KeySpawnMaxDepth, Section: agents, Label: "child depth", Help: "Maximum recursive spawn depth; maximum 16.", Default: "1"},
		{Key: prefs.KeySpawnFanoutCap, Section: agents, Label: "child fanout cap", Help: "Agent launches per task; 0 removes the cap, maximum 1000.", Default: strconv.Itoa(prefs.DefaultSpawnFanoutCap)},
		{Key: prefs.KeySpawnDefaultExploreAgent, Section: agents, Label: "explore agent", Help: "Profile for unnamed explore children; empty inherits parent/planner."},
		{Key: prefs.KeySpawnDefaultVerifyAgent, Section: agents, Label: "verify agent", Help: "Profile for unnamed verify children; empty inherits parent/planner."},
		{Key: prefs.KeySpawnDefaultImplementAgent, Section: agents, Label: "implement agent", Help: "Profile for unnamed implement children; empty inherits parent/planner."},
		{Key: prefs.KeySpawnDefaultExploreProvider, Section: agents, Label: "explore provider", Help: "Unnamed explore target; built-in deepseek/deepseek-flash.", Default: "deepseek"},
		{Key: prefs.KeySpawnDefaultExploreModel, Section: agents, Label: "explore model", Help: "Unnamed explore model; ignored with a named profile.", Default: "deepseek-flash"},
		{Key: prefs.KeySpawnDefaultVerifyProvider, Section: agents, Label: "verify provider", Help: "Unnamed verify target; built-in openai-codex/gpt-6-luna.", Default: prefs.DefaultProvider},
		{Key: prefs.KeySpawnDefaultVerifyModel, Section: agents, Label: "verify model", Help: "Unnamed verify model; ignored with a named profile.", Default: "gpt-6-luna"},
		{Key: prefs.KeySpawnDefaultImplementProvider, Section: agents, Label: "implement provider", Help: "Unnamed implement target; built-in openai-codex/gpt-6-sol.", Default: prefs.DefaultProvider},
		{Key: prefs.KeySpawnDefaultImplementModel, Section: agents, Label: "implement model", Help: "Unnamed implement model; ignored with a named profile.", Default: "gpt-6-sol"},
		{Key: prefs.KeySpawnExploreMaxIterations, Section: agents, Label: "explore iterations", Help: "Explore child cap; 0 inherits child max, maximum 1000.", Default: strconv.Itoa(prefs.DefaultSpawnExploreMaxIterations)},
		{Key: prefs.KeySpawnVerifyMaxIterations, Section: agents, Label: "verify iterations", Help: "Verify child cap; 0 inherits child max, maximum 1000.", Default: strconv.Itoa(prefs.DefaultSpawnVerifyMaxIterations)},
		{Key: prefs.KeySpawnImplementMaxIterations, Section: agents, Label: "implement iterations", Help: "Implement child cap; 0 inherits child max, maximum 1000.", Default: strconv.Itoa(prefs.DefaultSpawnImplementMaxIterations)},
		{Key: prefs.KeySpawnMaxConcurrent, Section: agents, Label: "max concurrent children", Help: "Running children per turn; 0 unbounded, maximum 256.", Default: strconv.Itoa(prefs.DefaultSpawnMaxConcurrent)},
		{Key: prefs.KeySpawnMaxRuntime, Section: agents, Label: "child runtime seconds", Help: "Child lifetime in seconds; 0 unbounded, maximum 604800.", Default: strconv.Itoa(prefs.DefaultSpawnMaxRuntime)},
		{Key: prefs.KeySpawnFallback, Section: agents, Label: "child routing fallback", Help: "Route unresolved child targets via planner, parent, or error.", Default: "planner", Choices: []string{"planner", "parent", "error"}},
		{Key: prefs.KeyProgramParallel, Section: tools, Label: "program parallel calls", Help: "Concurrent call_many reads; 0 uses built-in default (8).", Default: strconv.Itoa(prefs.DefaultProgramParallelCalls)},
		{Key: prefs.KeyProgrammaticTools, Section: tools, Label: "programmatic tools", Help: "Use bounded Starlark program for read/search tools.", Default: "on", Choices: onOff},
		{Key: prefs.KeyProgramOutputRecovery, Section: tools, Label: "program output recovery", Help: "Retain oversized program results temporarily for paged reads.", Default: "off", Choices: onOff},
		{Key: prefs.KeyProgramForegroundBash, Section: tools, Label: "program foreground bash", Help: "Allow guarded foreground shell calls inside program scripts.", Default: "off", Choices: onOff},
		{Key: prefs.KeyProgramEdit, Section: tools, Label: "program edit", Help: "Allow guarded anchor edits inside build-mode program scripts.", Default: "off", Choices: onOff},
		{Key: prefs.KeyEnableBackground, Section: tools, Label: "background processes", Help: "Expose tools for starting and managing background jobs.", Default: "on", Choices: onOff},
		{Key: prefs.KeyMaxAliveProcesses, Section: tools, Label: "max alive processes", Help: "Terminal-only concurrent background bash process cap; restart required.", Default: "16"},
		{Key: prefs.KeyProcessOutputBuffer, Section: tools, Label: "process output lines", Help: "Terminal-only retained lines per background process; restart required.", Default: "10000"},
		{Key: prefs.KeyEditor, Section: tools, Label: "editor command", Help: "Terminal-only external editor command; empty uses environment defaults."},
		{Key: prefs.KeyPlanFirst, Section: guardrails, Label: "plan first", Help: "Require a plan before the first workspace change.", Default: prefs.DefaultPlanFirst, Choices: onOff},
		{Key: prefs.KeyReadBeforeWrite, Section: guardrails, Label: "read before write", Help: "Warn or block when the agent edits a file it has not read.", Default: "off", Choices: []string{"off", "advisory", "strict"}},
		{Key: prefs.KeyTestEditGuard, Section: guardrails, Label: "test edit guard", Help: "Choose how the harness checks changes to tests.", Default: "off", Choices: []string{"off", "advisory", "strict"}},
		{Key: prefs.KeyImprovementGuard, Section: guardrails, Label: "improvement loop", Help: "Check the agent’s progress during repeated attempts.", Default: "on", Choices: onOff},
		{Key: prefs.KeySkillHints, Section: guardrails, Label: "skill hints", Help: "Suggest relevant skills during recovery.", Default: "on", Choices: onOff},
		{Key: prefs.KeyDecomposeJudge, Section: guardrails, Label: "decompose judge", Help: "LLM verdict for repeatedly failing tools.", Default: prefs.DefaultDecomposeJudge, Choices: onOff},
		{Key: prefs.KeyJudgeProvider, Section: guardrails, Label: "judge provider", Help: "Built-in verdict route is deepseek/deepseek-flash.", Default: "deepseek"},
		{Key: prefs.KeyJudgeModel, Section: guardrails, Label: "judge model", Help: "Model for LLM verdicts; (active) inherits main target.", Default: "deepseek-flash"},
		{Key: prefs.KeyShellGuard, Section: guardrails, Label: "shell policy", Help: "Choose how the harness checks shell commands before execution.", Default: prefs.DefaultShellGuard, Choices: []string{"auto", "strict", "lenient", "off"}},
		{Key: prefs.KeySandbox, Section: guardrails, Label: "shell sandbox", Help: "New agent shells, jobs and terminals. Off uses OS permissions. ZARLCODE_SANDBOX takes priority.", Default: prefs.DefaultSandbox, Choices: onOff},
		{Key: prefs.KeySudoAskpass, Section: guardrails, Label: "sudo askpass", Help: "Allow the terminal client to prompt for sudo -A. Does not grant privileges.", Default: prefs.DefaultSudoAskpass, Choices: onOff},
		{Key: prefs.KeyVerifyTests, Section: guardrails, Label: "verify command", Help: "Shell command for headless verification. Reset to clear it."},
		{Key: prefs.KeyVerifyAttempts, Section: guardrails, Label: "verify attempts", Help: "Headless verification attempt limit. One means no retries.", Default: "1"},
		{Key: prefs.KeyCredentialProtection, Section: guardrails, Label: "credential protection", Help: "Global for all workspaces. Changing this migrates stored credentials.", Default: prefs.CredentialProtectionPassphrase, Choices: []string{prefs.CredentialProtectionPassphrase, prefs.CredentialProtectionOff}},
		{Key: prefs.KeyEnableWeb, Section: web, Label: "web tools", Help: "Expose web_search and web_fetch.", Default: "on", Choices: onOff},
		{Key: prefs.KeySearchProvider, Section: web, Label: "web search provider", Help: "Search backend; Brave requires a separately managed credential.", Default: "searxng", Choices: []string{"searxng", "brave"}},
		{Key: prefs.KeySearxngURL, Section: web, Label: "searxng url", Help: "Search endpoint; empty uses the local default.", Default: engine.DefaultSearxngURL},
		{Key: prefs.KeyEnableComputer, Section: web, Label: "computer tools", Help: "Expose browser computer tools. Host permissions still apply.", Default: "on", Choices: onOff},
		{Key: prefs.KeyChromeBinPath, Section: web, Label: "chrome path", Help: "Browser binary path; empty auto-detects."},
		{Key: prefs.KeyComputerBrowserVisible, Section: web, Label: "show browser", Help: "Show the browser window used by computer tools.", Default: "off", Choices: onOff},
		{Key: prefs.KeyEnableMCP, Section: mcp, Label: "mcp tools", Help: "Expose MCP management tools. Existing server approvals still apply.", Default: "on", Choices: onOff},
		{Key: prefs.KeyMCPToolExposure, Section: mcp, Label: "mcp schema exposure", Help: "Deferred activates selected remote schemas; direct advertises all.", Default: prefs.DefaultMCPToolExposure, Choices: []string{"deferred", "direct"}},
		{Key: prefs.KeyTheme, Section: desktop, Label: "theme", Help: "Terminal-only color theme; available names depend on the installed themes.", Default: theme.DarkDefault().Name},
		{Key: prefs.KeyConfirmQuit, Section: desktop, Label: "confirm quit", Help: "Terminal-only Ctrl+C confirmation.", Default: "on", Choices: onOff},
		{Key: prefs.KeyNotificationSounds, Section: desktop, Label: "notification sounds", Help: "Terminal-only bell on completion or all plan-step updates.", Default: prefs.DefaultNotificationSounds, Choices: []string{"off", "completion", "all"}},
		{Key: prefs.KeyPprofAddr, Section: diagnostics, Label: "pprof address", Help: "Terminal-only Go diagnostics listen address; restart required."},
		{Key: prefs.KeyTraceFile, Section: diagnostics, Label: "trace file", Help: "Terminal-only execution trace output path; restart required."},
		{Key: prefs.KeyUpgradeSource, Section: diagnostics, Label: "upgrade source", Help: "Terminal-only CLI upgrade source (repository or local path)."},
		{Key: prefs.KeyUpgradeRestart, Section: diagnostics, Label: "upgrade restart", Help: "Terminal-only restart after CLI upgrade.", Default: "false", Choices: []string{"false", "true"}},
		{Key: prefs.KeyUpgradeDryRun, Section: diagnostics, Label: "upgrade dry run", Help: "Terminal-only preview CLI upgrade without installation.", Default: "false", Choices: []string{"false", "true"}},
		{Key: prefs.KeyUpgradeBinPath, Section: diagnostics, Label: "upgrade binary path", Help: "Terminal-only CLI upgrade install path."},
	}
	for i := range rows {
		rows[i].Choices = append([]string(nil), rows[i].Choices...)
	}
	return rows
}

// Validate checks a single editable setting's syntax. Provider membership and
// provider/model pairing require a separate registry-aware check by the caller.
// An empty value clears an editable override.
func Validate(key, value string) error {
	var field *Field
	fields := Catalog()
	for i := range fields {
		if fields[i].Key == key {
			field = &fields[i]
			break
		}
	}
	if field == nil {
		return fmt.Errorf("unknown preference %q", key)
	}
	if key == prefs.KeyCredentialProtection {
		return fmt.Errorf("credential protection requires a separate migration")
	}
	if value == "" {
		return nil
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("preference %q must be one line", key)
	}
	if len(field.Choices) != 0 {
		for _, choice := range field.Choices {
			if choice == value {
				return nil
			}
		}
		return fmt.Errorf("invalid choice for %q", key)
	}
	switch key {
	case prefs.KeyVerifyAttempts:
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return fmt.Errorf("verify attempts must be a positive integer")
		}
	case prefs.KeyTemperature:
		n, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(n) || n < 0 || n > 1 {
			return fmt.Errorf("temperature must be between 0 and 1")
		}
	case prefs.KeyLiteLLMBaseURL:
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
			strings.ContainsAny(value, "?#\\ ") || strings.HasSuffix(u.Host, ":") || strings.Contains(u.EscapedPath(), "/v1/") {
			return fmt.Errorf("litellm url must be an HTTP(S) gateway root without credentials or query")
		}
		if port := u.Port(); port != "" {
			n, err := strconv.ParseUint(port, 10, 16)
			if err != nil || n == 0 {
				return fmt.Errorf("invalid litellm port")
			}
		}
	default:
		max := 0
		switch key {
		case prefs.KeyMaxIterations, prefs.KeySpawnMaxIterations, prefs.KeySpawnExploreMaxIterations,
			prefs.KeySpawnVerifyMaxIterations, prefs.KeySpawnImplementMaxIterations, prefs.KeyFanoutCap, prefs.KeySpawnFanoutCap:
			max = 1000
		case prefs.KeySpawnMaxDepth:
			max = 16
		case prefs.KeySpawnMaxConcurrent:
			max = 256
		case prefs.KeySpawnMaxRuntime:
			max = 604800
		case prefs.KeyReserveTokens, prefs.KeyToolResultMaxKB, prefs.KeyToolResultMaxLines,
			prefs.KeyResponseTimeout, prefs.KeySpawnAwaitTimeout, prefs.KeySpawnAwaitMaxTimeout,
			prefs.KeyProgramParallel, prefs.KeyMaxAliveProcesses, prefs.KeyProcessOutputBuffer:
			// No explicit upper bound in the terminal settings dialog.
		default:
			return nil
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || max > 0 && n > max {
			return fmt.Errorf("invalid non-negative number for %q (maximum %d)", key, max)
		}
	}
	return nil
}
