package ui

//go:generate go run github.com/zarldev/goenums@v0.7.1-0.20261122185235-ff05cc677dc1 -interfaces text -f inspector_tab_enum.go

// inspectorTab identifies the selected inspector surface. The zero value is live activity.
type inspectorTab int

const (
	live         inspectorTab = iota // live
	output                           // output
	input                            // input
	raw                              // raw
	plan                             // plan
	changes                          // changes
	diff                             // diff
	file                             // file
	processes                        // processes
	terminalView                     // terminal
	preview                          // preview
	agents                           // agents
	git                              // git
	catalog                          // catalog
	review                           // review
)
