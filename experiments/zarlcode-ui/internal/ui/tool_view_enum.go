package ui

//go:generate go run github.com/zarldev/goenums@v0.7.1-0.20261122185235-ff05cc677dc1 -interfaces text -f tool_view_enum.go

// toolView controls only the projection of calls between conversation messages.
type toolView int

const (
	ordered     toolView = iota // ordered
	byTool                      // by-tool
	summaryView                 // summary
)
