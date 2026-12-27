package tools

//go:generate go tool goenums -f tool_kind_enum.go

// toolKind describes one facet of a tool, not its authority or error kind.
type toolKind int

const (
	unknownToolFacet toolKind = iota // invalid invalid
	filesystem                       // filesystem
	inspection                       // inspection
	search                           // search
	catalogue                        // catalogue
	network                          // network
	shell                            // shell
	process                          // process
	mutation                         // mutation
	anchored                         // anchored
	planning                         // planning
	computer                         // computer
	generation                       // generation
	delegation                       // delegation
	collaboration                    // collaboration
	orchestration                    // orchestration
	dynamic                          // dynamic
	remote                           // remote
	interpreter                      // interpreter
	recovery                         // recovery
	historical                       // historical
)
