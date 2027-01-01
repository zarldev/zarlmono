package coderunner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

type observedSource struct {
	tools.Source
	guard *LoopGuard
}

// Observe attaches the synthetic program boundary to the same window as
// GuardedSource. The wrapper delegates all dispatch and does not cache results.
func (g *LoopGuard) Observe(src tools.Source) tools.Source {
	return &observedSource{Source: src, guard: g}
}

func (s *observedSource) ForgetTask(id taskscope.ID) {
	s.guard.ForgetTask(id)
	if inner, ok := s.Source.(interface{ ForgetTask(taskscope.ID) }); ok {
		inner.ForgetTask(id)
	}
}

func hash(v any) digest {
	body, err := json.Marshal(v)
	if err != nil {
		return digest{}
	}
	return sha256.Sum256(body)
}

func readKey(ctx context.Context, call tools.ToolCall, plan bool) (digest, code.ReadFileHLArgs, bool) {
	a, err := tools.DecodeArgs[code.ReadFileHLArgs](call.Arguments)
	if err != nil || a.Path == "" || len(a.Path) > 4096 {
		return digest{}, a, false
	}
	a.Path = filepath.Clean(a.Path)
	if a.Limit <= 0 {
		a.Limit = 2000
	}
	if a.HashLen == 0 {
		a.HashLen = 4
	}
	a.Offset = max(0, a.Offset)
	return hash([]any{code.ToolNameRead, a, taskscope.WorkModeFrom(ctx).String(), plan}), a, true
}

// Never probe outside the workspace, even when delegated read policy would
// allow that. Unknown revisions can be observed but cannot authorize a skip.
func (g *LoopGuard) revision(path string) digest {
	if !filepath.IsLocal(path) {
		return digest{}
	}
	info, err := g.ws.OSRoot().Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return digest{}
	}
	revision := fileRevision(info)
	if revision == nil {
		return digest{}
	}
	return hash([]any{info.Size(), info.ModTime().UnixNano(), info.Mode(), revision})
}

func (s *observedSource) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	g := s.guard
	var o observation
	var path string
	if call.ToolName == code.ToolNameRead {
		key, a, ok := readKey(ctx, call, g.plan())
		if ok {
			path = a.Path
			o.key = key
			o.resource = hash(path)
			for tool := range s.Tools(ctx) {
				spec := tool.Definition()
				if spec.Name != call.ToolName {
					continue
				}
				if spec.Manifest.TracksRead() && !spec.ChangesWorkspace() && !spec.DispatchBarrier && spec.Access() == tools.WorkspaceAccesses.READ {
					o.revision = g.revision(path)
				}
				break
			}
		}
	}
	res, err := s.Source.Execute(ctx, call)
	if ctx.Err() != nil {
		return res, err
	}
	if res != nil {
		g.record(ctx, call, o, path, res, err)
	} else if err != nil {
		g.record(ctx, call, o, path, tools.Failure(call.ID, err), err)
	}
	return res, err
}

func (g *LoopGuard) record(ctx context.Context, call tools.ToolCall, o observation, path string, res *tools.ToolResult, err error) {
	id := taskscope.IDFrom(ctx)
	o.success = err == nil && res.Success
	data := res.Data
	if !o.success {
		data = []string{res.Error, fmt.Sprint(err)}
	}
	switch call.ToolName {
	case code.ToolNameRead:
		if path == "" {
			return
		}
		o.preemptible = o.success && o.revision != (digest{}) && o.revision == g.revision(path) && len(res.Effects) == 0 && len(res.Parts) == 0 && len(res.AdmissionReferences) == 0
	case code.ToolNameEdit, code.ToolNameWrite, code.ToolNameWriteAppend:
		// Even a stale anchor or a partial failure must allow a targeted refresh.
		g.mu.Lock()
		c := g.tasks[id]
		c.invalidate(hash(filepath.Clean(call.Arguments.String("path", ""))))
		g.tasks[id] = c
		g.mu.Unlock()
		return
	case code.ToolNameBash:
		args, e := tools.DecodeArgs[code.BashArgs](call.Arguments)
		if e != nil || args.Background {
			return
		}
		args.Description = ""
		o.key = hash([]any{call.ToolName, args})
	case program.ToolName:
		if res.ProgramFailure.ReceiptIssued {
			return
		}
		// The children, not the script's formatting or timing wrapper, supply
		// evidence. Count a no-call program once by its exact input and output.
		if result, ok := data.(program.Result); ok {
			if result.Stats.ToolCalls != 0 {
				return
			}
			data = result.Output
		} else if res.ProgramFailure.AttemptedCalls != 0 {
			return
		}
	case spawn.ToolNameAgentSpawn:
		// Task receipts differ per dispatch, even for the identical delegation.
		if o.success {
			data = "delegated"
		}
	case code.ToolNameBashOutput:
		if out, ok := data.(code.BashOutputResult); ok && out.Snapshot.Running && g.waiting(id, out.Snapshot) {
			return
		}
	case program.ToolNameOutputRead:
		if page, ok := data.(program.OutputPage); ok {
			g.advance(id, call.Arguments.String("receipt", ""), page.NextOffset)
		}
	case spawn.ToolNameAgentAwait, spawn.ToolNameAgentStatus:
		if task, ok := data.(map[string]any); ok && task["status"] == spawn.AgentTaskStates.RUNNING.String() {
			// The host owns an actual bounded wait. Polls without a transition do
			// not get an unbounded exemption just because their timestamps differ.
			if call.ToolName == spawn.ToolNameAgentAwait && task["timed_out"] == true {
				return
			}
			data = []any{task["task_id"], task["status"]}
		}
	case code.ToolNameGrep, code.ToolNameGlob, code.ToolNameLs, "file_map", "retrieve_code", "list_skills", "list_agents", "skill_load", "instruction_load", "list_instructions":
	default:
		return
	}
	if o.key == (digest{}) {
		o.key = hash([]any{call.ToolName, call.Arguments})
	}
	o.outcome = hash(data)
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.tasks[id]
	if o.key == (digest{}) || o.outcome == (digest{}) {
		c.current.incomplete = true
	} else {
		c.current.add(o)
	}
	g.tasks[id] = c
}

func (g *LoopGuard) waiting(id taskscope.ID, s code.OutputSnapshot) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.tasks[id]
	now := time.Now()
	process := hash(s.ID)
	for i, w := range c.waits {
		if w.process != process {
			continue
		}
		if s.StdoutCursor > w.stdout || s.StderrCursor > w.stderr {
			w.stdout, w.stderr = max(w.stdout, s.StdoutCursor), max(w.stderr, s.StderrCursor)
			w.waitUntil = now.Add(30 * time.Second)
			c.waits[i] = w
		}
		return now.Before(w.waitUntil)
	}
	if len(c.waits) == windowSize {
		c.waits = c.waits[1:]
	}
	c.waits = append(c.waits, processWait{process: process, stdout: s.StdoutCursor, stderr: s.StderrCursor, waitUntil: now.Add(30 * time.Second)})
	g.tasks[id] = c
	return true
}
