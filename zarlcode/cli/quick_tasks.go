package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

type taskDates struct {
	When   string `json:"when" doc:"today, tomorrow, upcoming (next 30 days including today), or a local YYYY-MM-DD date"`
	Titles bool   `json:"titles,omitempty" doc:"True only to identify the requested tasks. Leave false for counts or availability."`
}

type namedTask struct {
	Due   string `json:"due"`
	Title string `json:"title"`
}

type taskAgenda struct {
	From    string         `json:"from"`
	Through string         `json:"through"`
	Due     map[string]int `json:"pending_tasks_by_local_due_date_or_time"`
	Tasks   []namedTask    `json:"tasks,omitempty"`
	Partial bool           `json:"partial"`
}

// Only requested titles leave the local projection. No notes, links or IDs.
// Dux stores all-day due dates at UTC midnight, not as local instants.
func pendingTasks(ctx context.Context, args taskDates) (taskAgenda, error) {
	now := time.Now()
	start, end := now, now
	switch args.When {
	case quickToday:
	case quickTomorrow:
		start = now.AddDate(0, 0, 1)
		end = start
	case "upcoming":
		end = now.AddDate(0, 0, 29)
	default:
		day, err := time.ParseInLocation(time.DateOnly, args.When, time.Local)
		if err != nil {
			return taskAgenda{}, tools.Validation("tasks", "Use today, tomorrow, upcoming or a YYYY-MM-DD date.")
		}
		start, end = day, day
	}
	unavailable := tools.Validation("tasks", "Calendar tasks unavailable. Do not infer an empty list.")
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return taskAgenda{}, unavailable
	}
	binary := filepath.Join(home, ".local/opt/dux-companions-2.1/usr/bin/dcal")
	env := []string{"HOME=" + home, quickSearchPath}
	if runtime := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(runtime) {
		env = append(env, "XDG_RUNTIME_DIR="+runtime)
	}
	var calendars []struct {
		ID           string `json:"id"`
		Hidden       bool   `json:"hidden"`
		SyncDisabled bool   `json:"syncDisabled"`
		HoldsTasks   bool   `json:"holdsTasks"`
	}
	data, ok := readLocalClient(ctx, binary, env, "ipc", "calendars.list", "--json")
	if !ok || json.Unmarshal(data, &calendars) != nil {
		return taskAgenda{}, unavailable
	}
	visible := make(map[string]bool)
	for _, cal := range calendars {
		if cal.ID != "" && cal.HoldsTasks && !cal.Hidden && !cal.SyncDisabled {
			visible[cal.ID] = true
		}
	}
	if len(visible) == 0 {
		return taskAgenda{}, unavailable
	}
	var list struct {
		Total int `json:"total"`
		Tasks []struct {
			CalendarID string `json:"calendarId"`
			Due        string `json:"due"`
			AllDay     bool   `json:"allDay"`
			Status     string `json:"status"`
			Summary    string `json:"summary"`
		} `json:"tasks"`
	}
	data, ok = readLocalClient(ctx, binary, env, "ipc", "tasks.list", "includeCompleted=false", "limit=500", "--json")
	if !ok || json.Unmarshal(data, &list) != nil || list.Tasks == nil {
		return taskAgenda{}, unavailable
	}
	result := taskAgenda{From: start.Format(time.DateOnly), Through: end.Format(time.DateOnly), Due: make(map[string]int), Partial: list.Total > len(list.Tasks)}
	for _, task := range list.Tasks {
		if !visible[task.CalendarID] || task.Status == "completed" || task.Status == "cancelled" || task.Due == "" {
			continue
		}
		due, err := time.Parse(time.RFC3339, task.Due)
		if err != nil {
			result.Partial = true
			continue
		}
		key := due.Format(time.DateOnly)
		if !task.AllDay {
			key = due.Local().Format("2006-01-02 15:04")
		}
		if key[:10] >= result.From && key[:10] <= result.Through {
			result.Due[key]++
			if args.Titles {
				if len(result.Tasks) >= 20 || len(task.Summary) > 240 || task.Summary == "" {
					result.Partial = true
					continue
				}
				result.Tasks = append(result.Tasks, namedTask{Due: key, Title: task.Summary})
			}
		}
	}
	return result, nil
}
