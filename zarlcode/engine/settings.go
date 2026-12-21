package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/home"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	backends "github.com/zarldev/zarlmono/zkit/ai/llm/backends"
	"github.com/zarldev/zarlmono/zkit/ai/llm/modelsdev"
	"github.com/zarldev/zarlmono/zkit/cache"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/vault"
)

// DefaultSearxngURL is the loopback endpoint published by the bundled service.
// SearXNG uses port 8080; llama-server conventionally uses 8081.
const DefaultSearxngURL = "http://127.0.0.1:8080"

// Settings bundles the persistence layer the TUI reads its configuration
// from: the sqlite store, the prefs funnel (plaintext settings + the
// vault-encrypted api_keys), and the provider registry. It's the SAME
// ~/.zarlcode/state.db plus vault key material the v1 shell uses, so preferences
// and stored credentials carry across both front-ends.
//
// Construct once at startup with OpenSettings; the settings overlay (later
// phase) reads and writes through the same handle.
type Settings struct {
	Store    *db.Store
	Svc      *prefs.Service
	Registry *backends.ProviderRegistry
	wsRoot   string

	// modelsDev is the live model-info source wired into Registry. The
	// warm goroutine (started by OpenSettings, cancelled in Close)
	// populates its cache off the hot path so the first cost lookup is
	// a cache hit rather than a blocking HTTP fetch.
	modelsDev *modelsdev.Source

	warmCancel context.CancelFunc
	warmDone   chan struct{}
	closeOnce  sync.Once
	closeErr   error
	ownsStore  bool
}

// providerKeyResolver adapts prefs.Service to the registry's tiny
// key-resolution interface, binding reads to effective scope (workspace
// then global) — the same precedence the runtime uses everywhere else.
type providerKeyResolver struct{ svc *prefs.Service }

func (r providerKeyResolver) GetKey(ctx context.Context, provider string) (string, error) {
	if r.svc == nil {
		return "", backends.ErrKeyNotFound
	}
	k, err := r.svc.GetKey(ctx, prefs.ScopeEffective, provider)
	if errors.Is(err, prefs.ErrNotFound) {
		return "", backends.ErrKeyNotFound
	}
	return k, err
}

// OpenSettings opens the shared state.db (applying migrations), loads the
// vault, and builds the prefs service + provider registry (seeded with the
// built-in providers + any persisted custom rows).
//
// Vault setup or unlock failure is non-fatal for ordinary settings and providers
// that need no stored credential. Explicit prompt cancellation is returned to the
// caller; otherwise credential reads and writes remain locked rather than falling
// back to plaintext. A failed store IS fatal — without it there's nowhere to read
// configuration from.
//
// passphrase is the explicit interactive setup/unlock prompt. Nil is the
// non-interactive path: it never reads ambient credential variables or prompts,
// and protected credentials remain locked. Only passphrase-derived credential
// encryption is supported. Unsupported credential rows are retained until the
// user explicitly replaces them.
func OpenSettings(ctx context.Context, wsRoot string, passphrase vault.PassphraseFunc) (*Settings, error) {
	return openSettings(ctx, wsRoot, passphrase, nil)
}

// OpenInteractiveSettings opens settings like OpenSettings, but interactive
// provider lookups use cached or static metadata while the worker refreshes it.
func OpenInteractiveSettings(ctx context.Context, wsRoot string, passphrase vault.PassphraseFunc) (*Settings, error) {
	return openSettings(ctx, wsRoot, passphrase, make(chan struct{}))
}

func openSettings(ctx context.Context, wsRoot string, passphrase vault.PassphraseFunc, refresh chan struct{}) (*Settings, error) {
	store, err := db.Open(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("open state.db: %w", err)
	}
	svc := prefs.NewService(store, nil, wsRoot)
	hasRows, err := svc.HasCredentialRows(ctx)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	mode, err := svc.CredentialProtection(ctx)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	var v *vault.Vault
	if hasRows && mode == prefs.CredentialProtectionPassphrase {
		dir, derr := db.DefaultDir()
		if derr != nil {
			_ = store.Close()
			return nil, derr
		}
		v, err = vault.Open(dir, passphrase)
		if errors.Is(err, context.Canceled) {
			_ = store.Close()
			return nil, err
		}
		if err != nil {
			slog.WarnContext(ctx, "vault unavailable; encrypted credentials locked", "err", err)
			v = nil
		}
	}
	endpoint, err := svc.LiteLLMBaseURL(ctx)
	invalid := errors.Is(err, prefs.ErrInvalidLiteLLMGateway)
	if err != nil && !invalid {
		_ = store.Close()
		return nil, fmt.Errorf("load LiteLLM gateway: %w", err)
	}
	defs := backends.BuiltinDefinitions()
	for i, def := range defs {
		if def.AdapterType != backends.AdapterTypes.LITELLM {
			continue
		}
		if invalid {
			// Keep the row editable, but never send a saved key to a fallback.
			defs[i].Enabled = false
			defs[i].BaseURL = ""
		} else if endpoint != "" {
			defs[i].BaseURL = endpoint
		}
	}
	s := newSettings(store, v, newModelsDevSource(refresh), wsRoot, defs)
	s.ownsStore = true
	if v != nil {
		if n, merr := s.Svc.MigrateCredentialProtection(ctx); merr != nil {
			slog.WarnContext(ctx, "credential encryption migration deferred", "err", merr)
		} else if n > 0 {
			slog.InfoContext(ctx, "encrypted plaintext credentials", "count", n)
		}
	}
	if err := s.Registry.Reload(ctx); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("reload provider registry: %w", err)
	}
	s.startModelsDevWarm(ctx, refresh)
	return s, nil
}

// NewSettings assembles Settings from already-open dependencies. It performs
// no I/O, reload, logging, or background work. OpenSettings owns those
// application-lifecycle operations; callers using this composition seam retain
// ownership of store and must close it themselves.
func NewSettings(store *db.Store, v *vault.Vault, src *modelsdev.Source, wsRoot string) *Settings {
	return newSettings(store, v, src, wsRoot, backends.BuiltinDefinitions())
}

func newSettings(store *db.Store, v *vault.Vault, src *modelsdev.Source, wsRoot string, defs []backends.ProviderDefinition) *Settings {
	svc := prefs.NewService(store, v, wsRoot)
	reg := backends.NewRegistry(
		backends.WithProviderDefinitions(defs),
		backends.WithStore(store),
		backends.WithRouteCachePolicyStore(store),
		backends.WithRouteProtocolStore(store),
		backends.WithSettingsService(providerKeyResolver{svc: svc}),
		backends.WithModelsDevSource(src),
	)
	return &Settings{Store: store, Svc: svc, Registry: reg, wsRoot: wsRoot, modelsDev: src}
}

// CredentialVaultExists reports whether the settings directory already has
// passphrase vault material. The TUI uses it to choose setup confirmation or
// an unlock prompt without reading terminal input outside Bubble Tea.
func (s *Settings) CredentialVaultExists() (bool, error) {
	dir, err := db.DefaultDir()
	if err != nil {
		return false, err
	}
	return vault.Exists(dir)
}

// SetupCredentialVault opens or creates the passphrase vault in the settings
// directory and atomically enables protection for subsequent OAuth writes.
func (s *Settings) SetupCredentialVault(ctx context.Context, passphrase string) error {
	dir, err := db.DefaultDir()
	if err != nil {
		return err
	}
	v, err := vault.Open(dir, func(bool, bool) (string, error) { return passphrase, nil })
	if err != nil {
		return err
	}
	s.Svc.SetVault(v)
	if _, err := s.Svc.EnableCredentialProtection(ctx); err != nil {
		s.Svc.SetVault(nil)
		return err
	}
	return nil
}

// SetupCredentialVaultAndSetKey opens or creates the passphrase vault in the
// settings directory and atomically enables protection with the pending key.
func (s *Settings) SetupCredentialVaultAndSetKey(
	ctx context.Context,
	passphrase string,
	scope prefs.Scope,
	provider,
	plaintext string,
) error {
	dir, err := db.DefaultDir()
	if err != nil {
		return err
	}
	v, err := vault.Open(dir, func(bool, bool) (string, error) { return passphrase, nil })
	if err != nil {
		return err
	}
	_, err = s.Svc.EnableCredentialProtectionWithKey(ctx, v, scope, provider, plaintext)
	return err
}

// SetupCredentialVaultAndSetMCPServer opens or creates the passphrase vault and
// atomically enables protection with the pending MCP endpoint and bearer token.
func (s *Settings) SetupCredentialVaultAndSetMCPServer(
	ctx context.Context,
	passphrase string,
	row db.MCPServerRow,
	authToken string,
) error {
	dir, err := db.DefaultDir()
	if err != nil {
		return err
	}
	v, err := vault.Open(dir, func(bool, bool) (string, error) { return passphrase, nil })
	if err != nil {
		return err
	}
	_, err = s.Svc.EnableCredentialProtectionWithMCPServer(ctx, v, row, authToken)
	return err
}

// newModelsDevSource builds a file-cached models.dev source. The cache
// lives under ~/.zarlcode/cache/modelsdev for cross-restart persistence;
// if that directory can't be resolved it downgrades to a per-process
// temp cache (NewFileCache never fails).
func newModelsDevSource(refresh chan<- struct{}) *modelsdev.Source {
	var store cache.Cache[string, modelsdev.Snapshot]
	if dir, err := home.CacheDir(); err == nil {
		store = cache.NewFileCache[string, modelsdev.Snapshot](
			cache.WithOSFileSystem[string, modelsdev.Snapshot](filepath.Join(dir, "modelsdev")),
		)
	} else {
		store = cache.NewFileCache[string, modelsdev.Snapshot]()
	}
	return modelsdev.New(store, modelsdev.WithRefreshSignal(refresh))
}

// startModelsDevWarm primes the cache once. Interactive lookups can request
// more work after expiry. The unbuffered signal coalesces requests while a
// refresh is already running; Close cancels and joins the sole worker.
func (s *Settings) startModelsDevWarm(ctx context.Context, refresh <-chan struct{}) {
	warmCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for warmCtx.Err() == nil {
			if err := s.modelsDev.Warm(warmCtx); err != nil && warmCtx.Err() == nil {
				slog.WarnContext(warmCtx, "models.dev warm", "err", err)
			}
			if refresh == nil {
				return
			}
			select {
			case <-warmCtx.Done():
				return
			case <-refresh:
			}
		}
	}()
	s.warmCancel = cancel
	s.warmDone = done
}

// Close cancels and joins the opener-owned models.dev warm worker, then closes
// the opener-owned store. Settings built with NewSettings borrow their store,
// so Close only joins any worker an opener has started.
func (s *Settings) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.warmCancel != nil {
			s.warmCancel()
			<-s.warmDone
		}
		if s.ownsStore && s.Store != nil {
			s.closeErr = s.Store.Close()
		}
	})
	return s.closeErr
}

// ConfirmQuit resolves the confirm_quit setting (effective scope). When unset or
// "on", the TUI shows a confirmation prompt before quitting. "off" disables it.
func (s *Settings) ConfirmQuit(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyConfirmQuit, "on") == "on"
}

const (
	notificationSoundsOff        = "off"
	notificationSoundsCompletion = "completion"
	notificationSoundsAll        = "all"
)

// NotificationSounds resolves terminal bell notifications. Valid values are
// "off", "completion", and "all"; unset or invalid values default to all.
func (s *Settings) NotificationSounds(ctx context.Context) string {
	value := s.setting(ctx, prefs.KeyNotificationSounds, prefs.DefaultNotificationSounds)
	switch value {
	case notificationSoundsOff, notificationSoundsCompletion, notificationSoundsAll:
		return value
	default:
		return prefs.DefaultNotificationSounds
	}
}

// SudoAskpass resolves whether sudo -A integration should be exposed to bash
// subprocesses. On by default: shell commands can request a TUI password
// prompt via a private Unix socket; passwords are never granted automatically.
func (s *Settings) SudoAskpass(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeySudoAskpass, prefs.DefaultSudoAskpass) == "on"
}

// ShellSandbox resolves whether bash subprocesses should run under the
// kernel-enforced workspace sandbox. Off by default; "on" requires confinement
// (subject to any explicit env override at launch).
func (s *Settings) ShellSandbox(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeySandbox, prefs.DefaultSandbox) == "on"
}

// PlanFirst resolves whether the plan-first guardrail is armed — the first
// workspace-changing call in a task is then refused until update_plan has run.
// On by default; an explicit "off" removes the planning prerequisite.
func (s *Settings) PlanFirst(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyPlanFirst, prefs.DefaultPlanFirst) == "on"
}

// Guard-mode string values shared by the read-before-write, test-edit, and
// shell-policy settings and the guardrail wiring in live.go that consumes them.
const (
	guardModeAdvisory = "advisory"
	guardModeStrict   = "strict"
)

// ReadBeforeWriteMode resolves the read-before-write guardrail mode. "off"
// disables it; "advisory" and "strict" both refuse blind edit/write calls
// until the task has first established local context.
func (s *Settings) ReadBeforeWriteMode(ctx context.Context) guardrails.ReadBeforeWriteMode {
	switch strings.ToLower(strings.TrimSpace(s.setting(ctx, prefs.KeyReadBeforeWrite, "off"))) {
	case guardModeAdvisory:
		return guardrails.ReadBeforeWriteAdvisory
	case guardModeStrict:
		return guardrails.ReadBeforeWriteStrict
	default:
		return guardrails.ReadBeforeWriteOff
	}
}

// TestEditMode resolves the interactive test-edit guardrail policy: "off"
// (default), "advisory", or "strict". Headless runs ignore this and stay
// strict for eval determinism; see LiveRunner.guardrailDepsFor.
func (s *Settings) TestEditMode(ctx context.Context) string {
	switch strings.ToLower(strings.TrimSpace(s.setting(ctx, prefs.KeyTestEditGuard, "off"))) {
	case guardModeAdvisory:
		return guardModeAdvisory
	case guardModeStrict:
		return guardModeStrict
	default:
		return "off"
	}
}

// AutoCompact resolves whether the runner compacts history automatically under
// context pressure. True (default) keeps the auto-compactor armed; "manual"
// disarms it so the user compacts on demand while the cockpit warns near the
// trigger. Manual compaction (CompactNow) works regardless of this setting.
func (s *Settings) AutoCompact(ctx context.Context) bool {
	return strings.ToLower(strings.TrimSpace(s.setting(ctx, prefs.KeyCompactionMode, "auto"))) != "manual"
}

// ImprovementGuard resolves whether the improvement-loop guardrail is armed.
// On by default; off drops it from the chain.
func (s *Settings) ImprovementGuard(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyImprovementGuard, "on") == "on"
}

// SkillHints resolves whether the skill-hint guardrail is armed. On by default;
// off drops it from the chain.
func (s *Settings) SkillHints(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeySkillHints, "on") == "on"
}

// Shell-policy mode strings for KeyShellGuard.
const (
	shellGuardLenient = "lenient"
	shellGuardOff     = "off"
)

// shellGuardMode returns the normalised KeyShellGuard value: "off" (default),
// "auto", "strict", or "lenient".
func (s *Settings) shellGuardMode(ctx context.Context) string {
	return strings.ToLower(strings.TrimSpace(s.setting(ctx, prefs.KeyShellGuard, prefs.DefaultShellGuard)))
}

// ShellGuardOff reports whether the static shell policy is switched off
// entirely. This is the default; other guardrails remain active, and saved
// "auto", "strict", or "lenient" choices still enable shell policy checks.
func (s *Settings) ShellGuardOff(ctx context.Context) bool {
	return s.shellGuardMode(ctx) == shellGuardOff
}

// ShellGuardLenient resolves the shell policy's leniency for the given sandbox
// state. "auto" follows the sandbox — lenient only when it is off;
// "strict" and "lenient" pin the choice regardless. "off" is moot here (the
// guardrail is dropped via ShellGuardOff before this is consulted) and falls to
// the auto branch. Kept as a resolver (rather than a bare mode) so the
// sandbox-follows default lives in one place.
func (s *Settings) ShellGuardLenient(ctx context.Context, sandboxOn bool) bool {
	switch s.shellGuardMode(ctx) {
	case guardModeStrict:
		return false
	case shellGuardLenient:
		return true
	default:
		return !sandboxOn
	}
}

// Temperature resolves the sampling temperature for completion requests. A
// zero return means "unset" — the runner leaves it off the request so the
// server's own default applies. A low value (e.g. 0.2) improves determinism
// for local models.
func (s *Settings) Temperature(ctx context.Context) float32 {
	v := strings.TrimSpace(s.setting(ctx, prefs.KeyTemperature, ""))
	if v == "" || v == "(default)" {
		return 0
	}
	f, err := strconv.ParseFloat(v, 32)
	if err != nil || f < 0 {
		return 0
	}
	return float32(f)
}

// ToolResultMaxBytes resolves the per-tool-result byte cap before tail
// truncation + spill, in bytes. Default 512 KiB.
func (s *Settings) ToolResultMaxBytes(ctx context.Context) int {
	return s.intSetting(ctx, prefs.KeyToolResultMaxKB, prefs.DefaultToolResultMaxKB) * 1024
}

// ToolResultMaxLines resolves the per-tool-result line cap. Default 3500.
func (s *Settings) ToolResultMaxLines(ctx context.Context) int {
	return s.intSetting(ctx, prefs.KeyToolResultMaxLines, prefs.DefaultToolResultMaxLines)
}

// SpawnFanoutCap resolves the per-task agent_spawn budget: how many sub-agents
// a single task may spawn before the fanout guardrail refuses further ones.
// Default 80; an explicit 0 removes the cap.
func (s *Settings) SpawnFanoutCap(ctx context.Context) int {
	return s.intSetting(ctx, prefs.KeySpawnFanoutCap, prefs.DefaultSpawnFanoutCap)
}

// SpawnEnabled reports whether sub-agent tools may be registered. Delegation is
// on by default and is controlled independently of the recursion-depth cap.
func (s *Settings) SpawnEnabled(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeySpawnEnabled, prefs.DefaultSpawnEnabled) == "on"
}

// ResponseTimeout resolves the stream-idle stall watchdog — how long the
// runner waits with no chunk from the model before cancelling the iteration.
// Default 600s. A non-positive setting falls back to the default rather than
// disabling stall detection, so a stray 0 can't wedge a run forever.
func (s *Settings) ResponseTimeout(ctx context.Context) time.Duration {
	secs := s.intSetting(ctx, prefs.KeyResponseTimeout, prefs.DefaultResponseTimeout)
	if secs <= 0 {
		secs = prefs.DefaultResponseTimeout
	}
	return time.Duration(secs) * time.Second
}

// FanoutCap resolves the per-tool exploration fan-out cap, defaulting to 80.
// An explicit 0 keeps the built-in per-tool defaults.
func (s *Settings) FanoutCap(ctx context.Context) int {
	return s.intSetting(ctx, prefs.KeyFanoutCap, prefs.DefaultFanoutCap)
}

// EnableMCP / EnableWeb / EnableBackground gate optional tool clusters. All on
// by default; turn off to shrink the tool surface for a lean local-model setup.
func (s *Settings) EnableMCP(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyEnableMCP, "on") == "on"
}

func (s *Settings) EnableWeb(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyEnableWeb, "on") == "on"
}

// EnableComputer gates model exposure of both computer tools, defaulting on.
// It does not disable host computer APIs or web_fetch's browser fallback.
func (s *Settings) EnableComputer(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyEnableComputer, "on") == "on"
}

func (s *Settings) EnableBackground(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyEnableBackground, "on") == "on"
}

func (s *Settings) ProgrammaticTools(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyProgrammaticTools, "on") == "on"
}

// ProgramEdit enables single, guarded anchor edits in root Build scripts.
func (s *Settings) ProgramEdit(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyProgramEdit, "off") == "on"
}

// ProgramForegroundBash opts into guarded foreground shell calls from program.
func (s *Settings) ProgramForegroundBash(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyProgramForegroundBash, "off") == "on"
}

// ProgramOutputRecovery enables bounded memory-only final-emission recovery.
// It is opt-in; ordinary program limits and exposure remain unchanged when off.
func (s *Settings) ProgramOutputRecovery(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyProgramOutputRecovery, "off") == "on"
}

// ProgrammaticParallelCalls resolves the maximum number of nested program tool
// calls that call_many may run concurrently. 0 keeps the program package default.
func (s *Settings) ProgrammaticParallelCalls(ctx context.Context) int {
	return s.intSetting(ctx, prefs.KeyProgramParallel, prefs.DefaultProgramParallelCalls)
}

// setting reads an effective-scope setting, returning def when unset or on
// error (config reads must never block startup).
func (s *Settings) setting(ctx context.Context, key, def string) string {
	if s == nil || s.Svc == nil {
		return def
	}
	if v, err := s.Svc.GetSetting(ctx, prefs.ScopeEffective, key); err == nil && v.Value != "" {
		return v.Value
	}
	return def
}

// Setting reads the effective value for key, falling back to def. It is the
// exported read accessor over the internal resolver, for callers and tests
// outside the engine package.
func (s *Settings) Setting(ctx context.Context, key, def string) string {
	return s.setting(ctx, key, def)
}

// SearxngURL resolves the web_search endpoint from the effective persisted
// search_searxng_url setting, falling back to the conventional local default.
// Ambient SEARXNG_URL is not consulted. The tool remains registered when the
// endpoint is unreachable so its error is visible rather than hiding the tool.
func (s *Settings) SearxngURL(ctx context.Context) string {
	return s.setting(ctx, prefs.KeySearxngURL, DefaultSearxngURL)
}

// SearchKeyProviderBrave is the api_keys provider tag under which the Brave
// Search API key for the web_search tool is stored.
const SearchKeyProviderBrave = "brave_search"

// SearchProvider resolves the web_search backend: "brave" or "searxng"
// (default). Unknown values fall back to searxng so a stale setting never
// drops the tool.
func (s *Settings) SearchProvider(ctx context.Context) string {
	switch strings.ToLower(strings.TrimSpace(s.setting(ctx, prefs.KeySearchProvider, "searxng"))) {
	case "brave":
		return "brave"
	default:
		return "searxng"
	}
}

// SearchKey resolves the web_search API key for the named provider from the
// api_keys vault (effective scope). Empty means no key configured; key errors
// (locked vault, missing row) degrade to empty so config reads never block
// startup.
func (s *Settings) SearchKey(ctx context.Context, provider string) string {
	if s == nil || s.Svc == nil {
		return ""
	}
	key, err := s.Svc.GetKey(ctx, prefs.ScopeEffective, provider)
	if err != nil {
		return ""
	}
	return key
}

// ChromeBinPath returns the configured Chrome/Chromium binary path for the
// web_fetch tool's chromedp browser fallback (effective scope). Empty means
// chromedp auto-detects via the standard platform search paths.
func (s *Settings) ChromeBinPath(ctx context.Context) string {
	return strings.TrimSpace(s.setting(ctx, prefs.KeyChromeBinPath, ""))
}

// Editor returns the configured external editor command (effective scope), or
// "" when unset — the caller then falls back to $ZARLCODE_EDITOR / $VISUAL /
// $EDITOR, then vi. The value may carry flags, e.g. "code -w".
func (s *Settings) Editor(ctx context.Context) string {
	return strings.TrimSpace(s.setting(ctx, prefs.KeyEditor, ""))
}

// PprofAddr returns the optional pprof/runtime-metrics listen address. Empty
// disables the profiling HTTP server.
func (s *Settings) PprofAddr(ctx context.Context) string {
	return strings.TrimSpace(s.setting(ctx, prefs.KeyPprofAddr, ""))
}

// TraceFile returns the optional runtime trace output path. Empty disables
// full-run trace capture.
func (s *Settings) TraceFile(ctx context.Context) string {
	return strings.TrimSpace(s.setting(ctx, prefs.KeyTraceFile, ""))
}

// ComputerBrowserVisible resolves whether the browser runs visibly.
func (s *Settings) ComputerBrowserVisible(ctx context.Context) bool {
	return s.setting(ctx, prefs.KeyComputerBrowserVisible, "off") == "on"
}
