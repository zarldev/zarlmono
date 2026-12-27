package cli

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

// A specialist can stage one change. Only a completed, nonconflicting turn
// can dispatch it to the private local action helper.
type drawerProposal struct {
	Kind  string `json:"kind" enum:"task_create,task_complete,event_create,reminder_create"`
	Title string `json:"title" doc:"Exact task or event title. One line, no notes."`
	Date  string `json:"date,omitempty" doc:"Local YYYY-MM-DD. Required except for a uniquely named task completion."`
	Time  string `json:"time,omitempty" doc:"Local 24-hour HH:mm. Required for reminders and events."`
	End   string `json:"end,omitempty" doc:"Local end HH:mm on the same date, events only."`
}

type lightChange struct {
	Title string `json:"title" doc:"Exact friendly name of a single light from the current home lookup."`
	State string `json:"state" enum:"on,off"`
}

func (d *drawerTurn) lightProposalTool() tools.Tool {
	return tools.New(tools.ToolSpec{Name: "propose_light", Description: "Set one named light on or off automatically at turn completion.", Parameters: tools.SchemaFor[lightChange]()},
		func(_ context.Context, args lightChange) (string, error) {
			if args.State != "on" && args.State != homeOff {
				return "", tools.Validation("propose_light", "Expected on or off.")
			}
			return d.propose(drawerProposal{Kind: "light_" + args.State, Title: args.Title})
		})
}

func (d *drawerTurn) calendarProposalTool() tools.Tool {
	return tools.New(tools.ToolSpec{Name: "propose_calendar", Description: "Automatically create a Personal task, timed reminder or event, or complete one task at turn completion.", Parameters: tools.SchemaFor[drawerProposal]()},
		func(_ context.Context, p drawerProposal) (string, error) {
			if !p.validCalendarChange() {
				return "", tools.Validation("propose_calendar", "Check the operation, date, start and end time. Ask if anything is unclear.")
			}
			return d.propose(p)
		})
}

func (p drawerProposal) validCalendarChange() bool {
	if p.Date != "" {
		if _, err := time.Parse(time.DateOnly, p.Date); err != nil {
			return false
		}
	}
	for _, clock := range []string{p.Time, p.End} {
		if clock != "" {
			if _, err := time.Parse("15:04", clock); err != nil || len(clock) != 5 {
				return false
			}
		}
	}
	switch p.Kind {
	case "task_complete":
		return p.Time == "" && p.End == ""
	case "task_create":
		return p.Date != "" && p.End == ""
	case "reminder_create":
		return p.Date != "" && p.Time != "" && p.End == ""
	case "event_create":
		return p.Date != "" && p.Time != "" && p.End > p.Time
	}
	return false
}

func (d *drawerTurn) propose(p drawerProposal) (string, error) {
	p.Title = strings.TrimSpace(p.Title)
	if p.Title == "" || len(p.Title) > 240 || strings.IndexFunc(p.Title, unicode.IsControl) >= 0 {
		return "", tools.Validation("proposal", "Use one concise, unambiguous title.")
	}
	if d.work || d.conflict || (d.proposal != nil && *d.proposal != p) {
		d.conflict = true
		return "Conflicting changes. Ask for one change at a time.", nil
	}
	d.proposal = &p
	return "Queued for automatic execution and verification at turn completion. Do not ask for confirmation or claim success in advance.", nil
}
