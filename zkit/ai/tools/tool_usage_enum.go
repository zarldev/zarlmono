package tools

//go:generate go tool goenums -f tool_usage_enum.go

// toolUsage describes how a resolved capability can be consumed.
type toolUsage int

const (
	unknownUsageFacet toolUsage = iota // invalid invalid
	direct                             // direct
	nested                             // nested
	single                             // single
	batch                              // batch
	serial                             // serial
	history                            // history
	reuse                              // reuse
	replay                             // replay
)
