package transcript

import (
	"fmt"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
)

// ReconcileControls appends durable request observations missing after an
// interruption. Recovery preserves existing attribution and validates duplicate
// payloads, without claiming to reconstruct their original timeline positions.
func ReconcileControls(thread Thread, controls []runner.ReplayControl) (Thread, error) {
	if len(controls) == 0 {
		return thread, nil
	}
	existing := make(map[string]string)
	for _, entry := range thread.Entries() {
		if entry.Kind == EntryKinds.ENTRYCONTROLCHANGE {
			existing[entry.ID] = entry.TurnID
		}
	}
	reducer := NewReducerFrom(thread)
	for _, control := range controls {
		turnID, ok := existing[control.ID]
		if !ok {
			turnID = control.TurnID
			if turnID == "" {
				turnID = "recovered-control:" + control.ID
			}
		}
		if _, err := reducer.Apply(ControlRecorded{TurnID: turnID, Control: control}); err != nil {
			return Thread{}, fmt.Errorf("reconcile request control %q: %w", control.ID, err)
		}
	}
	return reducer.Thread(), nil
}
