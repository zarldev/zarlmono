package ui

import "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"

// ArtworkPreviewCache retains raw artwork and native terminal commands within
// independent presentation budgets. Its zero value is ready for use; use it on
// the UI event-loop thread, not concurrently.
type ArtworkPreviewCache struct {
	cache                              map[string]previewCacheEntry
	order                              []string
	bytes, commandBytes, commandBuilds int
}

// ArtworkPreviewUsage reports current presentation occupancy and command builds.
type ArtworkPreviewUsage struct {
	Entries, RawBytes, CommandBytes, CommandBuilds int
}

// Usage returns a snapshot of the cache's bounded occupancy.
func (p *ArtworkPreviewCache) Usage() ArtworkPreviewUsage {
	return ArtworkPreviewUsage{len(p.cache), p.bytes, p.commandBytes, p.commandBuilds}
}

// Store retains a detached positive artwork asset. Empty PNGs are never cached.
func (p *ArtworkPreviewCache) Store(a music.Artwork) {
	if a.ID == "" || len(a.PNG) == 0 {
		return
	}
	a = a.Clone()
	p.storeArtwork(artwork{url: a.ID, png: a.PNG, width: a.Width, height: a.Height, fallbackRows: a.FallbackRows, preparedVersion: a.PreparedVersion})
}

// Find returns an independent artwork snapshot and marks it recently used.
func (p *ArtworkPreviewCache) Find(url string) (music.Artwork, bool) {
	entry, ok := p.lookup(url)
	if !ok {
		return music.Artwork{}, false
	}
	a := entry.art
	return (music.Artwork{ID: a.url, PNG: a.png, Width: a.width, Height: a.height, FallbackRows: a.fallbackRows, PreparedVersion: a.preparedVersion}).Clone(), true
}

// Prepare builds native commands for a retained asset at the given strip top.
// The PNG is uploaded without resampling; unchanged geometry is reused.
func (p *ArtworkPreviewCache) Prepare(url string, top int) {
	entry, ok := p.cache[url]
	if !ok || len(entry.art.png) == 0 {
		return
	}
	x, y, cols, rows := previewRect(entry.art.width, entry.art.height)
	geometry := previewGeometry{x, top + y, cols, rows, 5}
	if cols == 0 || rows == 0 || (entry.geometry == geometry && (entry.frame != "" || entry.tooLarge)) {
		return
	}
	p.commandBytes -= len(entry.frame) + len(entry.placement)
	entry.frame, entry.placement = "", ""
	if len(entry.art.png) > previewCacheBytes {
		entry.geometry, entry.tooLarge = geometry, true
		p.cache[url] = entry
		return
	}
	p.commandBuilds++
	entry.frame = kittyPreviewFrame(x, geometry.y, cols, rows, entry.art.png)
	entry.placement = kittyPreviewPlacement(x, geometry.y, cols, rows, entry.art.png)
	entry.geometry, entry.tooLarge = geometry, false
	p.commandBytes += len(entry.frame) + len(entry.placement)
	p.cache[url] = entry
	for _, key := range p.order {
		if p.commandBytes <= previewCommandBytes {
			break
		}
		if key == url {
			continue
		}
		old := p.cache[key]
		p.commandBytes -= len(old.frame) + len(old.placement)
		old.frame, old.placement = "", ""
		p.cache[key] = old
	}
}

// Commands returns prepared commands only when the requested geometry matches.
// It never builds commands or changes cache occupancy.
func (p *ArtworkPreviewCache) Commands(url string, top int) (string, string) {
	entry, ok := p.cache[url]
	if !ok || len(entry.art.png) == 0 {
		return "", ""
	}
	x, y, cols, rows := previewRect(entry.art.width, entry.art.height)
	if entry.geometry != (previewGeometry{x, top + y, cols, rows, 5}) {
		return "", ""
	}
	return entry.frame, entry.placement
}

// Clear discards artwork and prepared commands, for example on account change.
func (p *ArtworkPreviewCache) Clear() {
	p.cache, p.order = nil, nil
	p.bytes, p.commandBytes = 0, 0
}

func (p *ArtworkPreviewCache) lookup(url string) (previewCacheEntry, bool) {
	entry, ok := p.cache[url]
	if ok && len(entry.art.png) == 0 {
		return previewCacheEntry{}, false
	}
	if ok {
		p.touch(url)
	}
	return entry, ok
}

func (p *ArtworkPreviewCache) touch(url string) {
	for i, key := range p.order {
		if key == url {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
	p.order = append(p.order, url)
}

func (p *ArtworkPreviewCache) storeArtwork(a artwork) {
	if a.url == "" || len(a.png) == 0 {
		return
	}
	if p.cache == nil {
		p.cache = make(map[string]previewCacheEntry)
	}
	entry := previewCacheEntry{art: a}
	if a.preparedVersion == 1 && len(a.fallbackRows) == 5 {
		copy(entry.thumbnail[:], a.fallbackRows)
	}
	if previous, exists := p.cache[a.url]; exists {
		p.bytes -= len(previous.art.png)
		p.commandBytes -= len(previous.frame) + len(previous.placement)
	}
	p.cache[a.url] = entry
	p.bytes += len(a.png)
	p.touch(a.url)
	for len(p.order) > previewCacheEntries || (p.bytes > previewCacheBytes && len(p.order) > 1) {
		p.remove(p.order[0])
	}
}

func (p *ArtworkPreviewCache) remove(url string) {
	entry := p.cache[url]
	p.bytes -= len(entry.art.png)
	p.commandBytes -= len(entry.frame) + len(entry.placement)
	delete(p.cache, url)
	for i, key := range p.order {
		if key == url {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
}
