package music

import "time"

// PlaybackSelection is the last successfully started, locally browsable playback context.
// It is metadata only; it never represents an active audio session.
type PlaybackSelection struct {
	TrackURI    string    `json:"TrackURI"`
	ContextID   string    `json:"ContextID"`
	ContextName string    `json:"ContextName"`
	Tracks      []Track   `json:"Tracks"`
	Index       int       `json:"Index"`
	PlayedAt    time.Time `json:"PlayedAt"`
}

func (PlaybackSelection) entity() {}

func (p PlaybackSelection) Clone() PlaybackSelection {
	p.Tracks = CloneTracks(p.Tracks)
	return p
}
