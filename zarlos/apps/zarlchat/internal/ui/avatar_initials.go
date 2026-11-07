package ui

import (
	"hash/fnv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

// Dark, distinct hues keep the light initials readable without borrowing theme
// success/error colours. Identity, not position or display name, selects the tile.
var initialsBackgrounds = [...]theme.Color{
	"#394b70", "#6a3f5f", "#32615a", "#624f31", "#55446f",
	"#365c74", "#6d4243", "#4d6041", "#46556b", "#6a4b38",
}

func initialsTile(id, name string, plain bool) []string {
	label := initials(name)
	line := fit(strings.Repeat(" ", max(0, (4-ansi.StringWidth(label))/2))+label, 4)
	rows := []string{line, avatarBlankRow}
	if plain {
		return rows
	}
	identity := id
	if identity == "" {
		identity = strings.ToLower(strings.TrimSpace(name))
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(identity))
	background := initialsBackgrounds[hash.Sum32()%uint32(len(initialsBackgrounds))]
	prefix := background.BG() + theme.Color("#f3f5f7").FG()
	for i, row := range rows {
		rows[i] = prefix + row + "\x1b[0m"
	}
	return rows
}
