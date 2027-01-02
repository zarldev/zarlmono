package ui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// detailRows is a display projection of redacted event data. The original
// payload remains available under Raw. Nothing in it is executed.
type detailRows struct {
	columns int
	rows    []line
}

func (d *detailRows) add(text string, tint color.NRGBA, strong bool) {
	if len(d.rows) >= 3500 {
		return
	}
	text = strings.ReplaceAll(ansi.Strip(text), "\t", "    ")
	for i, part := range strings.Split(ansi.Hardwrap(text, d.columns, true), "\n") {
		d.rows = append(d.rows, line{text: part, tint: tint, heading: strong, soft: i > 0})
		if len(d.rows) == 3500 {
			d.rows = append(d.rows, line{text: "[remaining detail omitted]", tint: amber})
			return
		}
	}
}

// markdown projects Markdown through the shared styled conversation renderer.
func (d *detailRows) markdown(text string) {
	if len(d.rows) >= 3500 {
		return
	}
	for _, row := range markdownRows(text, d.columns) {
		if len(d.rows) == 3500 {
			d.rows = append(d.rows, line{text: "[remaining detail omitted]", tint: amber})
			return
		}
		d.rows = append(d.rows, row)
	}
}
func (d *detailRows) title(text string) { d.add(text, steel, true) }
func (d *detailRows) plain(text string) {
	for row := range strings.SplitSeq(text, "\n") {
		shade := ink
		switch {
		case strings.HasPrefix(row, "@@"), strings.HasPrefix(row, "diff "):
			shade = mauve
		case strings.HasPrefix(row, "+"), strings.HasPrefix(row, "ok\t"), strings.HasPrefix(row, "PASS"):
			shade = sage
		case strings.HasPrefix(row, "-"), strings.HasPrefix(row, "FAIL"), strings.HasPrefix(row, "[stderr]"), strings.HasPrefix(row, "stderr  "):
			shade = salmon
		}
		d.add(row, shade, false)
	}
}

func decodeValue(text string) (any, bool) {
	text = strings.TrimSpace(text)
	if text == "" || (text[0] != '{' && text[0] != '[') || !json.Valid([]byte(text)) {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	returnValue := dec.Decode(&v)
	return v, returnValue == nil
}
func friendlyName(name string) string {
	switch name {
	case "program":
		return "tool batch"
	case "bash":
		return "shell"
	case "grep":
		return "search"
	case "read":
		return "read"
	case "ls":
		return "list files"
	case "write":
		return "write"
	case "edit":
		return "edit"
	case "update_plan":
		return "update plan"
	case "save_plan":
		return "save plan"
	case "save_plan_append":
		return "extend plan"
	case "agent_spawn":
		return "start sub-agent"
	case "agent_await":
		return "wait for sub-agent"
	case "agent_status":
		return "sub-agent status"
	case "agent_stop":
		return "stop sub-agent"
	case "list_agent_tasks":
		return "list sub-agents"
	case "agent_completion":
		return "sub-agent result"
	}
	return strings.ToLower(strings.ReplaceAll(name, "_", " "))
}
func summary(call session.Call) string {
	if call.Kind == session.ActivityImage {
		if call.ImagePath != "" {
			return "Generated image · " + call.ImagePath
		}
		return "Generate image"
	}
	if call.Name == "program" && len(call.Children) > 0 {
		return fmt.Sprintf("tool batch  ·  %d calls", len(call.Children))
	}
	hint := strings.Join(strings.Fields(call.Hint), " ")
	if strings.HasPrefix(hint, "{") || strings.HasPrefix(hint, "[") {
		hint = ""
	}
	return strings.TrimSpace(friendlyName(call.Name) + "  " + hint)
}

func (d *detailRows) fields(value any, depth int) {
	if depth > 8 || len(d.rows) >= 3500 {
		return
	}
	pad := strings.Repeat("  ", depth)
	switch v := value.(type) {
	case []any:
		if len(v) == 0 {
			d.add(pad+"no results", muted, false)
		}
		for i, item := range v {
			if len(d.rows) >= 3500 {
				break
			}
			if _, obj := item.(map[string]any); obj && i > 0 {
				d.add("", muted, false)
			}
			d.fields(item, depth)
		}
	case map[string]any:
		if ok, found := v["ok"].(bool); found {
			name, _ := v["name"].(string)
			if name == "" {
				name = "operation"
			}
			args, _ := v["args"].(map[string]any)
			label := strings.TrimSpace(friendlyName(name) + "  " + transcript.ToolArgHint(name, args))
			if ok {
				d.add(pad+"✓  "+label, sage, true)
			} else {
				d.add(pad+"×  "+label, salmon, true)
			}
			if msg, ok := v["error"].(string); ok && msg != "" {
				d.add(pad+msg, salmon, false)
			}
			if data := v["data"]; data != nil {
				if name == "read" && ok {
					path, _ := args["path"].(string)
					if text, found := data.(string); found {
						if body, markdown := markdownRead(path, text); markdown {
							d.markdown(body)
							return
						}
					}
				}
				d.fields(data, depth+1)
			}
			return
		}
		if path, ok := v["file"].(string); ok && v["line"] != nil && v["text"] != nil {
			d.title(fmt.Sprintf("%s%s:%v", pad, path, v["line"]))
			d.add(pad+fmt.Sprint(v["text"]), ink, false)
			return
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if len(keys) == 0 {
			d.add(pad+"none", muted, false)
		}
		for _, k := range keys {
			if v[k] == nil || len(d.rows) >= 3500 {
				continue
			}
			name := pad + strings.ReplaceAll(k, "_", " ")
			switch val := v[k].(type) {
			case []any:
				d.title(fmt.Sprintf("%s  ·  %d", name, len(val)))
				d.fields(val, depth+1)
			case map[string]any:
				d.title(name)
				d.fields(val, depth+1)
			case string:
				if val == "" {
					continue
				}
				if k == "command" {
					d.add(pad+"$ "+val, amber, true)
				} else if strings.Contains(val, "\n") || k == "script" {
					d.title(name)
					d.plain(val)
				} else {
					d.add(name+"   "+val, ink, false)
				}
			default:
				d.add(fmt.Sprintf("%s   %v", name, val), muted, false)
			}
		}
	case string:
		if nested, ok := decodeValue(v); ok {
			d.fields(nested, depth+1)
		} else {
			d.plain(pad + v)
		}
	default:
		d.add(pad+fmt.Sprint(v), ink, false)
	}
}

func (d *detailRows) payload(text string) {
	if obj, ok := decodeValue(text); ok {
		d.fields(obj, 0)
	} else {
		d.plain(text)
	}
}

// markdownResult recognizes a successful read of an explicitly named Markdown file.
// Untyped output, shell output and diffs stay literal.
func markdownResult(call session.Call, output string) (string, bool) {
	if call.Name != "read" {
		return "", false
	}
	input, ok := decodeValue(call.Input)
	if !ok {
		return "", false
	}
	args, ok := input.(map[string]any)
	if !ok {
		return "", false
	}
	path, _ := args["path"].(string)
	return markdownRead(path, output)
}

func markdownRead(path, output string) (string, bool) {
	if !strings.EqualFold(path[max(0, strings.LastIndex(path, ".")):], ".md") {
		return "", false
	}
	// read returns line-numbered text, not JSON. Strip only a consistently
	// numbered result so unrelated output cannot masquerade as Markdown.
	var body strings.Builder
	previous := -1
	for row := range strings.SplitSeq(strings.TrimSuffix(output, "\n"), "\n") {
		number, content, found := strings.Cut(row, "\t")
		if !found {
			prefix, value, separated := strings.Cut(row, "|")
			line, hash, anchored := strings.Cut(prefix, ":")
			if !separated || !anchored || len(hash) != 4 {
				return "", false
			}
			number, content, found = line, value, true
		}
		index, err := strconv.Atoi(number)
		if !found || err != nil || index < 1 || previous >= 0 && index != previous+1 {
			return "", false
		}
		if previous >= 0 {
			body.WriteByte('\n')
		}
		body.WriteString(content)
		previous = index
	}
	return body.String(), previous >= 0
}
func (d *detailRows) tool(call session.Call, tab InspectorTab, output string) {
	if tab == InspectorTabs.RAW {
		d.title("input")
		d.plain(call.Input)
		d.title("output")
		d.plain(output)
		return
	}
	if tab == InspectorTabs.INPUT {
		d.title("input")
		d.payload(call.Input)
		return
	}
	if call.Name != "program" && call.Hint != "" {
		d.title(summary(call))
	}
	if call.Name == "bash" && call.Parent != "" && !call.Done && output == "" {
		d.add("running · output on completion", amber, false)
		return
	}
	if call.SkipReason != "" {
		d.add("Skipped before dispatch: "+call.SkipReason, muted, false)
	} else if call.Failure != "" {
		d.add(call.Failure, salmon, true)
		if call.ProgramDiagnostic != "" {
			d.add(call.ProgramDiagnostic, amber, false)
		} else if call.Name == "program" {
			d.add("Failure stage and call counts unknown", muted, false)
		}
	}
	if call.Done {
		d.title("output")
	} else {
		d.add("live output", amber, true)
	}
	if output == "" {
		if call.Done {
			d.add("no output", muted, false)
		} else {
			d.add("waiting for output…", muted, false)
		}
		return
	}
	if call.Preview && call.Done {
		d.add("last retained preview", amber, false)
	}
	if body, ok := markdownResult(call, output); ok {
		d.markdown(body)
	} else {
		d.payload(output)
	}
}

func (d *detailRows) plan(t *session.Thread, filter planFilter, ids []int) {
	switch filter {
	case planMarkdown:
		d.savedPlans(t, ids)
		return
	case planOperations:
		d.planLog(t, ids)
		return
	}
	completed, total := t.PlanProgress()
	if total == 0 {
		d.add("no plan published yet.", muted, false)
		d.plain("Ask the agent for a step-by-step plan in the conversation.")
		if len(ids) > 0 {
			d.plain("See Markdown for saved documents or Operations for plan activity.")
		}
		return
	}
	if filter == planAllSteps {
		for step := range t.PlanSteps() {
			d.planStep(step)
		}
		return
	}
	if completed == total {
		d.add("All steps complete. See All steps for the checklist.", sage, false)
		return
	}
	if t.ActivePlanSteps() > 0 {
		d.title("In progress")
		for step := range t.PlanSteps() {
			if step.Status == code.StepStatuses.INPROGRESS {
				d.planStep(step)
			}
		}
	}
	if total-completed-t.ActivePlanSteps() > 0 {
		d.title("Remaining")
		for step := range t.PlanSteps() {
			if step.Status != code.StepStatuses.COMPLETED && step.Status != code.StepStatuses.INPROGRESS {
				d.planStep(step)
			}
		}
	}
}
