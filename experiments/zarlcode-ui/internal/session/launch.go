// Package session connects desktop views to zarlcode's existing LiveRunner.
package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	goruntime "runtime"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	agentmcp "github.com/zarldev/zarlmono/zkit/agent/mcp"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/ai/tools/dynamic"
	"github.com/zarldev/zarlmono/zkit/ai/tools/search"
	"github.com/zarldev/zarlmono/zkit/db"
    "github.com/zarldev/zarlmono/zkit/options"
)

// Launch binds each new session to a workspace and a zarlcode provider target.
// The returned settings belong to the session, not to an individual turn.
type Launch struct {
	Root string
    ReadOnly bool // fixed harness policy for this conversation, not a mode toggle
	Store    *db.Store // borrowed for the window lifetime; absent for transient sessions
	VaultDir string    // directory paired with Store; never inferred from the project
	Prepare  func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error)
	Platform *platform.Platform
}

// One live runner per session preserves the harness's own context, program
// outputs, process manager, plan, MCP connections and agent lifetimes.
type runtime struct {
	feed
	archive
	live      *engine.LiveRunner
	settings  *engine.Settings
	ws        code.Workspace
	processes *code.ProcessManager
}

// TerminalSandbox resolves a newly opened PTY independently of any running turn.
// A transient Linux terminal without a preferences store uses the release default.
func (l Launch) TerminalSandbox(ctx context.Context) (code.Sandboxer, error) {
	if l.ReadOnly { return nil,errors.New("terminal disabled for read-only sessions") }
    if l.Store == nil {
		enabled, overridden := sandbox.EnvOverride()
		if !overridden {
			enabled = prefs.DefaultSandbox == "on"
		}
		return engine.ShellSandbox(enabled, l.Root, sandbox.DefaultPolicy(l.Root), sandbox.New)
	}
	return shellSandbox(ctx, engine.NewSettings(l.Store, nil, nil, l.Root), l.Root)
}

func shellSandbox(ctx context.Context, s *engine.Settings, root string) (code.Sandboxer, error) {
	enabled, err := s.ResolveShellSandbox(ctx, goruntime.GOOS, func(context.Context) (bool, error) {
		return false, errors.New("select a shell sandbox preference in settings → guardrails")
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errSettings, err)
	}
	sb, err := engine.ShellSandbox(enabled, root, sandbox.DefaultPolicy(root), sandbox.New)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errSandbox, err)
	}
	return sb, nil
}

func (r *runtime) open(ctx context.Context, setup Launch) error {
	ws, err := code.NewWorkspace(setup.Root)
	if err != nil {
		return fmt.Errorf("%w: %w", errWorkspace, err)
	}
	s, target, err := setup.Prepare(ctx, ws.Root())
	if err != nil {
		_ = ws.Close()
		return fmt.Errorf("%w: %w", errPrepare, err)
	}
	// Use one resolved policy for the runner and its managed processes.
	sb, err := shellSandbox(ctx, s, ws.Root())
	if err != nil {
		_ = s.Close()
		_ = ws.Close()
		return err
	}
	maxAlive, lines := s.ProcessLimits(ctx)
	pm := code.NewProcessManager(ws, code.WithMaxAliveProcesses(maxAlive), code.WithProcessOutputBuffer(lines), code.WithProcessSandbox(sb))
	opts:=[]options.Option[engine.LiveRunner]{
		engine.WithSettings(s), engine.WithLiveSink(&r.feed), engine.WithUnattendedExecution(),
		engine.WithSandbox(sb), engine.WithProcessManager(pm),
    }
    if setup.ReadOnly {opts=append(opts,engine.WithReadOnlyTasks())}
    live:=engine.NewLiveRunner(target.Provider,ws,target.Spec.Model,opts...)
	r.live, r.ws, r.settings, r.processes = live, ws, s, pm
	live.ApplyTarget(target)
	limits := s.Limits(ctx)
	live.SetLimits(limits.ReserveTokens, limits.MaxIterations, limits.SpawnMaxIterations, limits.SpawnMaxDepth)
	if s.EnableWeb(ctx) {
		if s.SearchProvider(ctx) == "brave" {
			live.SetWebSearch(search.NewBrave(s.SearchKey(ctx, engine.SearchKeyProviderBrave)))
		} else {
			live.SetWebSearch(search.NewSearxng(s.SearxngURL(ctx)))
		}
	}
	if s.EnableMCP(ctx) {
		if err := r.attachMCP(ctx); err != nil {
			r.close()
			return fmt.Errorf("%w: %w", errMCP, err)
		}
	}
	return nil
}

// Only previously enabled configurations can be connected. Resolving the
// allowlist does not launch a process or connect a server at window startup.
func (r *runtime) attachMCP(ctx context.Context) error {
	servers, err := r.settings.Store.ListMCPServers(ctx)
	if err != nil {
		return fmt.Errorf("read MCP approvals: %w", err)
	}
	allowed := make(map[string]dynamic.MCPConnSpec)
	for _, server := range servers {
		if !server.Enabled {
			continue
		}
		transport, err := dynamic.ParseTransport(server.Transport)
		if err != nil {
			continue
		}
		spec := dynamic.MCPConnSpec{Type: transport, Command: server.Command, Args: server.Args, Env: server.Env, BaseURL: server.BaseURL}
		if server.AuthRequired {
			key, err := r.settings.Svc.GetKey(ctx, prefs.ScopeEffective, prefs.MCPAuthKeyProvider(server.Name))
			if err != nil || key == "" {
				continue
			}
			spec.AuthToken = key
		}
		allowed[server.Name] = spec
	}
	host := tools.NewRegistry()
	reg := dynamic.NewMCPRegistry(host, agentmcp.NotifierFor(r.live.QueueInjector()))
	reg.SetConnectPolicy(engine.NewMCPConnectPolicy(allowed))
	r.live.AttachMCP(reg, host)
	return nil
}

func (r *runtime) close() {
	if r.live == nil {
		return
	}
	ctx := context.Background()
	liveErr := r.live.Close(ctx)
	r.processes.Close(ctx)
	if err := errors.Join(liveErr, r.settings.Close(), r.ws.Close()); err != nil {
		slog.Warn("desktop: session shutdown incomplete")
	}
	r.live = nil
}
