package transcript

import (
	"encoding/json"
	"fmt"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
)

// ApplyWaitingForInputs records a wait transition accepted by the live turn
// owner. Restoring the resulting record does not restart the wait.
func (r *Reducer) ApplyWaitingForInputs(event runner.WaitingForInputs) (InputWaitChanged, Change, error) {
	text := "Child-result wait ended."
	if event.Waiting {
		text = "Child-result wait started."
	}
	fact := InputWaitChanged{TurnID: string(event.TaskID), Text: text, Waiting: event.Waiting}
	change, err := r.Apply(fact)
	return fact, change, err
}

// AppliedAdmission pairs one recorded occurrence with its canonical changes.
// The same reference can occur multiple times in a delivery.
type AppliedAdmission struct {
	Event  InputAdmitted
	Change Change
}

// ApplyInputsAdmitted records inputs accepted by the receiving turn, in
// message and reference order. On error it returns the applied prefix.
func (r *Reducer) ApplyInputsAdmitted(event runner.InputsAdmitted) ([]AppliedAdmission, error) {
	var applied []AppliedAdmission
	admit := func(text string, admission InputAdmission) error {
		fact := InputAdmitted{TurnID: string(event.TaskID), Text: text, Admission: admission}
		change, err := r.Apply(fact)
		if err != nil {
			return err
		}
		applied = append(applied, AppliedAdmission{Event: fact, Change: change})
		return nil
	}
	// Explicit tool results carry references only. An unrecognized automatic
	// observation must never turn into an explicit admission.
	if len(event.Messages) == 0 {
		for _, ref := range event.References {
			text := fmt.Sprintf("Result %s/%s admitted through explicit tool output.", ref.Namespace, ref.ID)
			if err := admit(text, InputAdmission{Namespace: ref.Namespace, ID: ref.ID, Explicit: true}); err != nil {
				return applied, err
			}
		}
		return applied, nil
	}
	for _, message := range event.Messages {
		var completion spawn.CompletionObservation
		if message.Observation.Version != 1 || json.Unmarshal([]byte(message.Content), &completion) != nil || completion.Kind != "agent_completion" {
			continue
		}
		text := fmt.Sprintf("Child %s: %s result admitted — reported evidence from its original assignment.", completion.Child, completion.State)
		for _, ref := range event.References {
			if ref.Namespace != "spawn.completion" || ref.ID != string(completion.Child) {
				continue
			}
			if err := admit(text, InputAdmission{Namespace: ref.Namespace, ID: ref.ID}); err != nil {
				return applied, err
			}
		}
	}
	return applied, nil
}
