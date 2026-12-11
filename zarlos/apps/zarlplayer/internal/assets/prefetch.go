package assets

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BatchPrefetch replaces the pending playlist with the latest distinct URL set.
func (s *Store) BatchPrefetch(ids []string) bool {
	seen := make(map[string]bool)
	batch := make([]string, 0, min(len(ids), 1000))
	for _, id := range ids {
		if len(batch) == 1000 {
			break
		}
		if ValidURL(id) && !seen[id] {
			seen[id] = true
			batch = append(batch, id)
		}
	}
	if len(batch) == 0 {
		return false
	}
	keys := append([]string(nil), batch...)
	sort.Strings(keys)
	key := strings.Join(keys, "\x00")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ctx.Err() != nil || s.prefetchKey == key {
		return false
	}
	s.prefetchKey = key
	if s.jobCancel != nil {
		s.jobCancel()
	}
	select {
	case old := <-s.prefetch:
		old.cancel()
	default:
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.jobCancel = cancel
	s.prefetch <- prefetchJob{batch, ctx, cancel}
	return true
}

func (s *Store) prefetchLoop() {
	defer s.prefetchWG.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case job := <-s.prefetch:
		prefetchItems:
			for _, id := range job.ids {
				if job.ctx.Err() != nil {
					break
				}
				s.mu.Lock()
				el := s.items[id]
				warm := false
				if el != nil {
					if r, ok := el.Value.(record); ok {
						warm = len(r.value.art.PNG) != 0
					}
				}
				s.mu.Unlock()
				if !warm && !s.prefetchDiskHit(job.ctx, id) {
					if !s.prefetchHeadroom() {
						break
					}
					_, _, _, _ = s.Get(job.ctx, id, false)
				}
				select {
				case <-job.ctx.Done():
					break prefetchItems
				case <-time.After(100 * time.Millisecond):
				}
			}
			job.cancel()
		}
	}
}

func (s *Store) prefetchDiskHit(ctx context.Context, id string) bool {
	if s.dir == "" {
		return false
	}
	path := s.path(id)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxImage {
		return false
	}
	// Existing prepared entries need no full PNG read or image decode just to prefetch.
	meta, err := os.Lstat(metadataPath(path))
	if err == nil && meta.Mode().IsRegular() && meta.Size() > 0 && meta.Size() <= maxMetadata {
		raw, err := os.ReadFile(metadataPath(path))
		if err == nil {
			var m preparedMetadata
			if json.Unmarshal(raw, &m) == nil && m.Version == preparedVersion && int64(m.PNGSize) == info.Size() && m.Width > 0 && m.Height > 0 && m.Width <= 2048 && m.Height <= 2048 && int64(m.Width)*int64(m.Height) <= 4_000_000 && validRows(m.FallbackRows) {
				return true
			}
		}
	}
	// Legacy sidecars are prepared by the normal local-only Get, never HTTP.
	art, _, _, _ := s.Get(ctx, id, true)
	return art.PreparedVersion == preparedVersion && len(art.PNG) > 0
}

func (s *Store) prefetchHeadroom() bool {
	if s.dir == "" {
		return true
	}
	dir := filepath.Join(s.dir, "artwork")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil {
		return false
	}
	var size int64
	var count int
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".img" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		size += info.Size()
		if meta, err := os.Lstat(metadataPath(filepath.Join(dir, entry.Name()))); err == nil && meta.Mode().IsRegular() {
			size += meta.Size()
		}
		count++
	}
	return count+1 < s.policy.MaxEntries && size+(8<<20) < s.policy.MaxBytes
}
