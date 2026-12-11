package music

// CloneTrack detaches the artist credits from a track.
func CloneTrack(t Track) Track {
	if t.Artists != nil {
		artists := make([]Artist, len(t.Artists))
		copy(artists, t.Artists)
		t.Artists = artists
	}
	return t
}

// CloneTracks detaches the slice and artist credits of each track.
func CloneTracks(tracks []Track) []Track {
	if tracks == nil {
		return nil
	}
	cloned := make([]Track, len(tracks))
	for i, track := range tracks {
		cloned[i] = CloneTrack(track)
	}
	return cloned
}
