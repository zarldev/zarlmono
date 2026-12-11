package ui

//go:generate go tool goenums --interfaces=text,json -f audio_mode_enum.go

// audioMode is the closed set of visible audio-panel layouts. The zero value
// preserves the initial spectrum view.
type audioMode int

const (
	spectrum audioMode = iota // spectrum
	lyrics                    // lyrics
	both                      // both
	none                      // none
)
