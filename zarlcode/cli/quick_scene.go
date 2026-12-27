package cli

import (
	"context"
	"regexp"
	"strings"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

type sceneRequest struct {
	Name     string `json:"name" doc:"Scene name, e.g. Focus. Empty for discovery."`
	Room     string `json:"room" doc:"Requested room, e.g. Office. Empty if unspecified."`
	Activate bool   `json:"activate" doc:"True only for an explicit request to activate this scene."`
}

type sceneChoice struct {
	Name string `json:"name"`
	Room string `json:"room,omitempty"`
}

type sceneResult struct {
	Choices []sceneChoice `json:"choices"`
	Outcome string        `json:"outcome"`
}

var sceneID = regexp.MustCompile(`^scene\.[a-z0-9_]+$`)
var lightID = regexp.MustCompile(`^light\.[a-z0-9_]+$`)

func lightingScene(e homeEntity) bool {
	if !sceneID.MatchString(e.ID) || e.State == homeUnavailable || len(e.Attrs.Members) == 0 {
		return false
	}
	for _, member := range e.Attrs.Members {
		if !lightID.MatchString(member) {
			return false
		}
	}
	return true
}

// Match displayed names, never guessed entity IDs. Only an exact match can
// reach the local executor; discovery itself has no write authority.
func (d *drawerTurn) sceneTool(states func(context.Context) ([]homeEntity, bool)) tools.Tool {
	spec := tools.ToolSpec{Name: "home_scenes", Description: "Discover lighting scenes or activate one automatically by name and room.", Parameters: tools.SchemaFor[sceneRequest]()}
	return tools.New(spec, func(ctx context.Context, q sceneRequest) (sceneResult, error) {
		name := strings.ToLower(strings.TrimSpace(q.Name))
		room := strings.ToLower(strings.TrimSpace(q.Room))
		if len(name) > 120 || len(room) > 100 || (q.Activate && name == "") {
			return sceneResult{}, tools.Validation("home_scenes", "Supply a specific scene name to activate.")
		}
		entities, ok := states(ctx)
		if !ok {
			return sceneResult{}, tools.Validation("home_scenes", "Home Assistant unavailable. No scene selected.")
		}
		result := sceneResult{Outcome: "Available lighting scenes in scope. No change proposed."}
		matches := 0
		var selected sceneChoice
		for _, e := range entities {
			label := strings.TrimSpace(e.Attrs.Name)
			if !lightingScene(e) || label == "" || len(label) > 120 {
				continue
			}
			title, area := strings.ToLower(label), strings.ToLower(e.Room)
			if room != "" && area != room && (area != "" || !strings.HasPrefix(title, room+" ")) {
				continue
			}
			choice := sceneChoice{Name: label, Room: e.Room}
			if len(result.Choices) < 20 {
				result.Choices = append(result.Choices, choice)
			}
			if title == name || (room != "" && title == room+" "+name) {
				matches++
				selected = choice
			}
		}
		if !q.Activate {
			return result, nil
		}
		if matches != 1 {
			result.Outcome = "No unique matching lighting scene. Ask for clarification; do not substitute another action."
			return result, nil
		}
		outcome, err := d.propose(drawerProposal{Kind: "scene_activate", Title: selected.Name})
		return sceneResult{Choices: []sceneChoice{selected}, Outcome: outcome}, err
	})
}
