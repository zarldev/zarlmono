package session

import (
	"fmt"

	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// PrepareProcessStop captures the live runner for this thread on the view
// thread. If no runner is available it returns false. Run the returned
// operation off the view thread at most once and join it before closing the
// owning thread. It sends TERM to the managed ID; the published manager may
// escalate to KILL after five seconds. Exited reports whether the manager
// observed a settled process, not whether our signal caused the exit.
func (t *Thread) PrepareProcessStop(id code.ProcessID) (stop func() (exited bool, err error), ok bool) {
	live := t.live
	if live == nil {
		return nil, false
	}
	return func() (bool, error) {
		info, _, err := live.KillProcess(id.String(), "TERM")
		if err != nil {
			return false, fmt.Errorf("stop managed process: %w", err)
		}
		return !info.Running, nil
	}, true
}
