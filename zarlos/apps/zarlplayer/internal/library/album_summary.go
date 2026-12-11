package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// AlbumSummary looks up an actual album ID in durable saved and artist metadata.
// Unknown metadata remains empty; this method never resolves or fetches an album.
func (s *Store) AlbumSummary(ctx context.Context, account, albumURI string) (music.SavedItem, bool, error) {
	if account == "" || !validSummaryAlbumURI(albumURI) {
		return music.SavedItem{}, false, errors.New("library: invalid album summary identity")
	}
	if err := s.ensureSaved(ctx); err != nil {
		return music.SavedItem{}, false, err
	}
	if err := s.ensureArtistCatalog(ctx); err != nil {
		return music.SavedItem{}, false, err
	}
	if _, err := s.db.ExecContext(ctx, artistPageDDL); err != nil {
		return music.SavedItem{}, false, err
	}
	var best music.SavedItem
	var bestAt int64
	found := false
	// Saved membership is indexed by (account,kind,id). Its legacy schema does
	// not contain label or release metadata; never substitute AddedAt for release.
	var ids string
	var added int64
	err := s.db.QueryRowContext(ctx, `SELECT i.name,i.artist,i.artist_ids,i.added_at,i.image_url,st.checked_at FROM saved_items i JOIN saved_state st ON st.account=i.account AND st.kind=i.kind WHERE i.account=? AND i.kind='albums' AND i.id=?`, account, albumURI).Scan(&best.Name, &best.Artist, &ids, &added, &best.ImageURL, &bestAt)
	if err == nil {
		best.ID = albumURI
		if err = json.Unmarshal([]byte(ids), &best.ArtistIDs); err != nil {
			return music.SavedItem{}, false, err
		}
		if added != 0 {
			best.AddedAt = time.Unix(0, added).UTC()
		}
		found = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return music.SavedItem{}, false, err
	}
	// The normalized artist catalogue permits an indexed ID lookup, avoiding
	// repeated decoding of a complete discography during hover navigation.
	rows, err := s.db.QueryContext(ctx, `SELECT i.payload,st.checked_at FROM artist_catalog_items i JOIN artist_catalog_state st ON st.account=i.account AND st.artist=i.artist WHERE i.account=? AND i.album_id=? ORDER BY st.checked_at DESC`, account, albumURI)
	if err != nil {
		return music.SavedItem{}, false, err
	}
	err = readRows(rows, func(rows *sql.Rows) error {
		for rows.Next() {
			var raw string
			var stamp int64
			if err := rows.Scan(&raw, &stamp); err != nil {
				return err
			}
			var item music.SavedItem
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				return err
			}
			if item.ID == albumURI {
				best, bestAt, found = mergeAlbumSummary(best, bestAt, found, item, stamp)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return music.SavedItem{}, false, err
	}
	// Paged snapshots are bounded at ten items per page. json_each filters by
	// actual ID in SQL rather than decoding each page for every hover.
	rows, err = s.db.QueryContext(ctx, `SELECT j.value,p.checked_at FROM artist_album_pages p, json_each(CASE WHEN json_valid(p.payload) THEN p.payload ELSE '{}' END,'$.Albums') j WHERE p.account=? AND json_extract(j.value,'$.ID')=? ORDER BY p.checked_at DESC`, account, albumURI)
	if err != nil {
		return music.SavedItem{}, false, err
	}
	err = readRows(rows, func(rows *sql.Rows) error {
		for rows.Next() {
			var raw string
			var stamp int64
			if err := rows.Scan(&raw, &stamp); err != nil {
				return err
			}
			var item music.SavedItem
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				return err
			}
			if item.ID == albumURI {
				best, bestAt, found = mergeAlbumSummary(best, bestAt, found, item, stamp)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return music.SavedItem{}, false, err
	}
	return best, found, nil
}

// Keep only actual metadata and prefer the newest snapshot for core identity.
func mergeAlbumSummary(best music.SavedItem, bestAt int64, found bool, item music.SavedItem, stamp int64) (music.SavedItem, int64, bool) {
	if !found || stamp > bestAt {
		item, best = best, item
		bestAt = stamp
	}
	if best.Label == "" {
		best.Label = item.Label
	}
	if best.Released == "" {
		best.Released = item.Released
	}
	if best.ImageURL == "" {
		best.ImageURL = item.ImageURL
	}
	return best, bestAt, true
}

func validSummaryAlbumURI(uri string) bool {
	if len(uri) != len("spotify:album:")+22 || uri[:len("spotify:album:")] != "spotify:album:" {
		return false
	}
	for _, c := range uri[len("spotify:album:"):] {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}
