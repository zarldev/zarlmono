package tui_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestAcceptedRunnerInputsMatchPlainTranscript(t *testing.T) {
	f := newBeforeFixture(t)
	ui := f.ui
	const session = "input-roundtrip"
	ui.SetSessionIdentity(session, "Input roundtrip", false, time.Now())
	deliver := func(msg tea.Msg) {
		t.Helper()
		_, cmd := ui.Update(msg)
		if cmd != nil {
			runUIBatch(t, ui, cmd)
		}
	}
	deliver(teasink.ConversationStartedMsg{TaskID: "turn", Prompt: "work"})
	plain := transcript.NewReducerFrom(ui.CanonicalThread())
	compare := func() {
		t.Helper()
		left, right := plain.Thread(), ui.CanonicalThread()
		a, err := left.RecordsSince(0)
		if err != nil {
			t.Fatal(err)
		}
		b, err := right.RecordsSince(0)
		if err != nil {
			t.Fatal(err)
		}
		if left.Revision() != right.Revision() || !reflect.DeepEqual(a, b) {
			t.Fatalf("runner and UI diverged: plain=%+v ui=%+v", a, b)
		}
		stored, err := f.store.GetSessionTranscript(t.Context(), session)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Revision != left.Revision() || ui.PersistedTranscriptRevision() != stored.Revision {
			t.Fatalf("stored=%d acknowledged=%d want=%d", stored.Revision, ui.PersistedTranscriptRevision(), left.Revision())
		}
		rows := make([]transcript.Record, len(stored.Entries))
		for i, e := range stored.Entries {
			rows[i] = transcript.Record{Sequence: e.Sequence, ID: e.EntryID, ParentID: e.ParentID,
				TurnID: e.TurnID, Kind: e.Kind, Revision: e.Revision, Payload: e.PayloadJSON}
		}
		if !reflect.DeepEqual(rows, a) {
			t.Fatalf("stored records = %+v, want %+v", rows, a)
		}
	}
	wait := func(waiting bool) {
		t.Helper()
		fact, change, err := plain.ApplyWaitingForInputs(runner.WaitingForInputs{TaskID: "turn", Waiting: waiting})
		if err != nil || fact.Waiting != waiting || !change.Changed() || change.Persistence != transcript.Persistences.PERSISTENCEIMMEDIATE {
			t.Fatalf("wait: %+v %+v %v", fact, change, err)
		}
		deliver(teasink.WaitingForInputsMsg{TaskID: "turn", Waiting: waiting})
		compare()
	}
	wait(true)
	ref := tools.AdmissionReference{Namespace: "spawn.completion", ID: "child"}
	observation := llm.Message{Observation: llm.ObservationProvenance{Version: 1, ID: "observation"}, Content: `{"kind":"agent_completion","child_id":"child","state":"completed"}`}
	for _, tc := range []struct {
		messages []llm.Message
		refs     []tools.AdmissionReference
		want     int
	}{
		{[]llm.Message{observation}, []tools.AdmissionReference{ref, ref}, 2},
		{[]llm.Message{observation}, []tools.AdmissionReference{ref, {Namespace: "other", ID: ref.ID}}, 1},
		{[]llm.Message{{Observation: observation.Observation, Content: "{"}}, []tools.AdmissionReference{ref}, 0},
		{nil, []tools.AdmissionReference{ref, {Namespace: "completion", ID: "second"}}, 2},
	} {
		before := plain.Thread().Revision()
		applied, err := plain.ApplyInputsAdmitted(runner.InputsAdmitted{TaskID: "turn", Messages: tc.messages, References: tc.refs})
		if err != nil || len(applied) != tc.want || (tc.want == 0 && plain.Thread().Revision() != before) {
			t.Fatalf("admissions: %+v %v", applied, err)
		}
		for i, got := range applied {
			if got.Event.TurnID != "turn" || got.Event.Admission.ID != tc.refs[i].ID || got.Event.Admission.Explicit != (len(tc.messages) == 0) ||
				!got.Change.Changed() || got.Change.Persistence != transcript.Persistences.PERSISTENCEIMMEDIATE {
				t.Fatalf("admission %d: %+v", i, got)
			}
			if len(got.Change.Records) != 1 || got.Change.Records[0].ID == "" {
				t.Fatalf("missing admission record: %+v", got.Change)
			}
			if i > 0 && got.Change.Records[0].ID == applied[i-1].Change.Records[0].ID {
				t.Fatal("admissions reused the same entry")
			}
		}
		deliver(teasink.InputsAdmittedMsg{TaskID: "turn", Messages: tc.messages, References: tc.refs})
		compare()
	}
	wait(false)
	deliver(teasink.WaitingForInputsMsg{TaskID: "stale", Waiting: true})
	compare()
}

func TestChildWaitOnlyUpdatesLiveActivity(t *testing.T) {
	ui := newActivityUI()
	for range 2 {
		ui.Update(teasink.WaitingForInputsMsg{TaskID: "turn", Waiting: true})
		assertLiveActivity(t, ui, "waiting for agents")
		ui.Update(teasink.WaitingForInputsMsg{TaskID: "turn", Waiting: false})
		assertLiveActivity(t, ui, "working")
	}
	if out := ansi.Strip(ui.View().Content); strings.Contains(out, "Child-result wait") {
		t.Fatalf("wait transitions leaked into chat:\n%s", out)
	}
}

func TestInputEventsProjectOnlyCurrentRun(t *testing.T) {
	ui := newActivityUI()
	ui.Update(teasink.WaitingForInputsMsg{TaskID: "turn", Waiting: true})
	assertLiveActivity(t, ui, "waiting for agents")
	ui.Update(teasink.WaitingForInputsMsg{TaskID: "other", Waiting: false})
	assertLiveActivity(t, ui, "waiting for agents")
	ui.Update(teasink.InputsAdmittedMsg{TaskID: "turn", References: []tools.AdmissionReference{{Namespace: "spawn.completion", ID: "child"}}, Messages: []llm.Message{{Observation: llm.ObservationProvenance{Version: 1, ID: "observation"}, Content: `{"kind":"agent_completion","child_id":"child","state":"completed"}`}}})
	out := ansi.Strip(ui.View().Content)
	if strings.Contains(out, "Child child: completed result admitted") {
		t.Fatalf("orphan admission leaked into conversation:\n%s", out)
	}
	entries := ui.CanonicalThread().Entries()
	if got := entries[len(entries)-1]; got.Kind != transcript.EntryKinds.ENTRYINPUTADMISSION || got.Payload.InputAdmission.ID != "child" {
		t.Fatalf("admission missing from canonical history: %#v", got)
	}
	ui.Update(teasink.InputsAdmittedMsg{TaskID: "other", References: []tools.AdmissionReference{{Namespace: "completion", ID: "stale"}}})
	if out := ansi.Strip(ui.View().Content); strings.Contains(out, "Result completion/stale") {
		t.Fatalf("stale admission displayed:\n%s", out)
	}
}

func TestRestoredInputEventsDoNotReviveWaiting(t *testing.T) {
	r := transcript.NewReducer()
	for _, event := range []any{
		transcript.InputWaitChanged{TurnID: "old", Text: "Child-result wait started.", Waiting: true},
		transcript.InputAdmitted{TurnID: "old", Text: "Historical result admitted.", Admission: transcript.InputAdmission{Namespace: "completion", ID: "child"}},
	} {
		if _, err := r.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	ui := tui.New()
	ui.RestoreCanonicalTranscript(r.Thread())
	ui.Update(tea.WindowSizeMsg{Width: 240, Height: 60})
	out := ansi.Strip(ui.View().Content)
	if strings.Contains(out, "Child-result wait") || !strings.Contains(out, "Historical result admitted.") || containsBraille(out) {
		t.Fatalf("historical input projection revived activity:\n%s", out)
	}
}

func TestAgentAdmissionsStayUnderCompletedAgent(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "automatic"
		if explicit {
			name = "explicit"
		}
		t.Run(name, func(t *testing.T) {
			live := newActivityUI()
			for _, id := range []string{"sibling", "child"} {
				live.Update(teasink.ConversationStartedMsg{TaskID: id, Depth: 1, AgentName: id, Prompt: "review work"})
				live.Update(teasink.ConversationEndedMsg{TaskID: id, Depth: 1, Reason: runner.TerminalCompleted})
			}
			event := teasink.InputsAdmittedMsg{TaskID: "turn", References: []tools.AdmissionReference{{Namespace: "spawn.completion", ID: "child"}}}
			want := "Result spawn.completion/child admitted through explicit tool output."
			if !explicit {
				event.Messages = []llm.Message{{Observation: llm.ObservationProvenance{Version: 1, ID: "observation"}, Content: `{"kind":"agent_completion","child_id":"child","state":"completed"}`}}
				want = "Child child: completed result admitted"
			}
			live.Update(event)
			live.Update(teasink.ConversationEndedMsg{TaskID: "turn", Reason: runner.TerminalCompleted})
			thread := live.CanonicalThread()
			for _, entry := range thread.Entries() {
				if entry.Kind == transcript.EntryKinds.ENTRYINPUTADMISSION && entry.TurnID != "turn" {
					t.Fatalf("presentation changed admission ownership: %#v", entry)
				}
			}
			records, err := thread.RecordsSince(0)
			if err != nil {
				t.Fatal(err)
			}
			restoredThread, err := transcript.FromRecords(thread.Revision(), records)
			if err != nil {
				t.Fatal(err)
			}
			restored := tui.New()
			restored.RestoreCanonicalTranscript(restoredThread)
			assertAdmissionUnderAgent(t, live, want)
			assertAdmissionUnderAgent(t, restored, want)
		})
	}
}

func assertAdmissionUnderAgent(t *testing.T, ui *tui.UI, want string) {
	t.Helper()
	ui.Update(tea.WindowSizeMsg{Width: 240, Height: 60})
	out := ansi.Strip(ui.View().Content)
	if strings.Contains(out, want) || containsBraille(out) {
		t.Fatalf("admission leaked into conversation or revived activity:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'a'})
	out = ansi.Strip(ui.View().Content)
	if !strings.Contains(out, "task: sibling") || strings.Contains(out, want) {
		t.Fatalf("admission routed to wrong agent:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	out = ansi.Strip(ui.View().Content)
	if !strings.Contains(out, "task: child") || !strings.Contains(out, "[complete]") || strings.Count(out, want) != 1 {
		t.Fatalf("completed agent detail missing admission:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'a'})
}
