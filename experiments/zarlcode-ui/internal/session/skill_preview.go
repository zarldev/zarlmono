package session

import (
	"context"
	"errors"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/catalog"
)

// SkillPreview loads one explicitly named local definition for display only.
// Names are compared to the source identity, never a fuzzy or clipped label.
// It does not invoke a tool, run a hook, or add instructions to model context.
func SkillPreview(ctx context.Context, root, name string) (string, error) {
	if root == "" || name == "" || strings.ContainsAny(name, `/\`) || profileText(name, 96) != name {
		return "", errors.New("invalid skill name")
	}
	skills, _ := catalog.LoadSkillsContext(ctx, root)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for _, skill := range skills {
		if skill.Name == name {
			return displayText(skill.Body), nil
		}
	}
	return "", errors.New("skill not found in the active workspace catalog")
}
