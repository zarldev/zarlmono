package computer

//go:generate go tool goenums -f render_kind_enum.go

// renderKind identifies the representation of a capture, not its source.
type renderKind int

const (
	// frame represents rasterized visual information.
	frame renderKind = iota // frame
	// semantic represents structured information about interactive content.
	semantic // semantic
)
