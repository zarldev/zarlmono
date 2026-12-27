package tui

import (
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
)

func (m *UI) applyInputEvent(event any) {
	switch event := event.(type) {
	case teasink.WaitingForInputsMsg:
		m.applyWaitingForInputs(event)
	case teasink.InputsAdmittedMsg:
		m.applyInputsAdmitted(event)
	}
}

func (m *UI) applyWaitingForInputs(event teasink.WaitingForInputsMsg) {
	if m.session.Run.acceptsActivity(event.TaskID, event.Depth) {
		m.session.Run.activity.waitingInputs = event.Waiting
	} else if event.Depth == 0 || !m.session.Run.Running {
		return
	} else if subagent := m.timeline.subAgent(event.TaskID); subagent == nil || subagent.closed {
		return
	}
	// Waits belong in live activity and canonical history, not chat notices.
	_, change, err := m.timeline.thread.ApplyWaitingForInputs(runner.WaitingForInputs{
		TaskID: taskscope.ID(event.TaskID), Depth: event.Depth, Waiting: event.Waiting,
	})
	if err != nil {
		panic("apply controlled input wait: " + err.Error())
	}
	m.timeline.observeTranscriptChange(change)
}

func (m *UI) applyInputsAdmitted(event teasink.InputsAdmittedMsg) {
	if !m.session.Run.Running || (event.Depth == 0 && !m.session.Run.acceptsActivity(event.TaskID, event.Depth)) {
		return
	}
	if event.Depth > 0 {
		subagent := m.timeline.subAgent(event.TaskID)
		if subagent == nil || subagent.closed {
			return
		}
	}
	applied, err := m.timeline.thread.ApplyInputsAdmitted(runner.InputsAdmitted{
		TaskID: taskscope.ID(event.TaskID), Depth: event.Depth, Messages: event.Messages, References: event.References,
	})
	for _, occurrence := range applied {
		m.timeline.observeTranscriptChange(occurrence.Change)
		fact := occurrence.Event
		if !fact.Admission.Explicit || fact.Admission.Namespace == "spawn.completion" {
			m.timeline.appendAgentAdmission(fact.Admission.ID, fact.Text)
		} else {
			m.timeline.appendNoticeForTurn(fact.TurnID, fact.Text)
		}
	}
	if err != nil {
		panic("apply controlled input admission: " + err.Error())
	}
}

// Admission follows completion, after the child leaves the active routing map.
// Find its retained row without reopening it or adding another lifecycle index.
func (tl *timeline) appendAgentAdmission(taskID, text string) {
	for i := len(tl.items) - 1; i >= 0; i-- {
		agents, ok := tl.items[i].(*groupItem)
		if !ok || agents.kind != groupAgents {
			continue
		}
		for j := len(agents.children) - 1; j >= 0; j-- {
			agent, ok := agents.children[j].(*subAgentItem)
			if ok && agent.taskID == taskID {
				agent.addNotice(text)
				return
			}
		}
	}
	// An orphan admission remains in canonical history, but must not create a
	// fake agent or a standalone comment in the main conversation.
}
