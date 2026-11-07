package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const trackMetadataDDL = `CREATE TABLE IF NOT EXISTS track_metadata (
 account TEXT NOT NULL, uri TEXT NOT NULL, payload TEXT NOT NULL,
 checked_at INTEGER NOT NULL, last_access INTEGER NOT NULL,
 PRIMARY KEY(account,uri))`

func objectTrack(t music.Track) (music.Track, bool) {
	if !strings.HasPrefix(t.URI, "spotify:track:") || len(t.URI) <= len("spotify:track:") {
		parts := strings.SplitN(t.URI, ":", 3)
		if len(parts) != 3 || parts[1] != "track" || parts[0] == "spotify" || len(parts[2]) == 0 {
			return music.Track{}, false
		}
		ref, err := (music.Ref{Provider: parts[0], Kind: music.TRACK, ID: t.URI}).Canonical()
		if err != nil || ref.ID != t.URI {
			return music.Track{}, false
		}
	}
	t.AddedAt = time.Time{}
	t.MetadataCheckedAt = time.Time{}
	return t, true
}

func (s *Store) ensureTrackMetadata(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, trackMetadataDDL)
	return err
}

// putTrackMetadataTx runs on the snapshot's transaction, never on the Store connection.
func putTrackMetadataTx(ctx context.Context, tx *sql.Tx, account string, tracks []music.Track, checked time.Time, snapshot bool) error {
	if account == "" || len(tracks) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, trackMetadataDDL); err != nil {
		return err
	}
	query := `INSERT INTO track_metadata(account,uri,payload,checked_at,last_access) VALUES(?,?,?,?,?)
 ON CONFLICT(account,uri) DO UPDATE SET payload=excluded.payload,checked_at=excluded.checked_at,last_access=excluded.last_access
 WHERE excluded.checked_at >= track_metadata.checked_at AND (excluded.payload != track_metadata.payload OR excluded.checked_at != track_metadata.checked_at)`
	if snapshot {
		// A playlist snapshot is not an object verification. Only a tagged object
		// can replace an existing payload, and even then it cannot refresh its clock.
		query = `INSERT INTO track_metadata(account,uri,payload,checked_at,last_access) VALUES(?,?,?,?,?)
 ON CONFLICT(account,uri) DO UPDATE SET payload=excluded.payload,last_access=excluded.last_access
 WHERE ? AND excluded.checked_at >= track_metadata.checked_at AND excluded.payload != track_metadata.payload`
	}
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer stmt.Close()
	// Only an admitted object verification may update playlist artwork.
	var mirror *sql.Stmt
	if !snapshot {
		mirror, err = tx.PrepareContext(ctx, `UPDATE tracks SET image_url=? WHERE account=? AND uri=? AND image_url IS NOT ?`)
		if err != nil {
			return err
		}
		defer mirror.Close()
	}
	for _, raw := range tracks {
		t, ok := objectTrack(raw)
		if !ok {
			continue
		}
		payload, err := json.Marshal(t)
		if err != nil {
			return err
		}
		stamp := checked
		if snapshot && !raw.MetadataCheckedAt.IsZero() {
			stamp = raw.MetadataCheckedAt
		}
		args := []any{account, t.URI, string(payload), stamp.UnixNano(), time.Now().UnixNano()}
		if snapshot {
			args = append(args, !raw.MetadataCheckedAt.IsZero())
		}
		result, err := stmt.ExecContext(ctx, args...)
		if err != nil {
			return err
		}
		if mirror != nil && t.ImageURL != "" {
			rows, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if rows > 0 {
				if _, err := mirror.ExecContext(ctx, t.ImageURL, account, t.URI, t.ImageURL); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Store) PutTrackMetadata(ctx context.Context, account string, tracks []music.Track, checked time.Time) error {
	if account == "" {
		return errors.New("library: empty metadata account")
	}
	return s.withTransaction(ctx, func(tx *sql.Tx) error {
		if err := putTrackMetadataTx(ctx, tx, account, tracks, checked, false); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) GetTrackMetadata(ctx context.Context, account string, uris []string) (map[string]music.CachedTrack, error) {
	out := make(map[string]music.CachedTrack)
	if account == "" || len(uris) == 0 {
		return out, nil
	}
	if err := s.ensureTrackMetadata(ctx); err != nil {
		return nil, err
	}
	// Deduplicate and bound the number of SQLite bind variables per query.
	seen := make(map[string]bool, len(uris))
	unique := make([]string, 0, len(uris))
	for _, uri := range uris {
		if !seen[uri] {
			seen[uri] = true
			unique = append(unique, uri)
		}
	}
	for start := 0; start < len(unique); start += 400 {
		end := min(start+400, len(unique))
		batch := unique[start:end]
		batchJSON, err := json.Marshal(batch)
		if err != nil {
			return nil, err
		}
		rows, err := s.db.QueryContext(ctx, `SELECT uri,payload,checked_at FROM track_metadata WHERE account=? AND uri IN (SELECT value FROM json_each(?))`, account, string(batchJSON))
		if err != nil {
			return nil, err
		}
		bad := make([]string, 0)
		err = readRows(rows, func(rows *sql.Rows) error {
			for rows.Next() {
				var uri, payload string
				var checked int64
				if err := rows.Scan(&uri, &payload, &checked); err != nil {
					return err
				}
				var t music.Track
				if json.Unmarshal([]byte(payload), &t) != nil || t.URI != uri {
					bad = append(bad, uri)
					continue
				}
				if _, ok := objectTrack(t); !ok {
					bad = append(bad, uri)
					continue
				}
				t.AddedAt = time.Time{}
				var stamp time.Time
				if checked > 0 {
					stamp = time.Unix(0, checked).UTC()
				}
				t.MetadataCheckedAt = stamp
				out[uri] = music.CachedTrack{Track: t, CheckedAt: stamp}
			}
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
		// Rows must be closed before writing: Store permits only one open connection.
		for _, uri := range bad {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM track_metadata WHERE account=? AND uri=?`, account, uri); err != nil {
				return nil, err
			}
		}
		// Legacy playlist snapshots can supply metadata without contacting a provider.
		missing := make([]string, 0, len(batch))
		for _, u := range batch {
			if _, ok := out[u]; !ok {
				missing = append(missing, u)
			}
		}
		if len(missing) == 0 {
			continue
		}
		missingJSON, err := json.Marshal(missing)
		if err != nil {
			return nil, err
		}
		rows, err = s.db.QueryContext(ctx, `SELECT uri,title,artist,album,image_url,duration_ms,label,released,fetched_at FROM (
   SELECT t.uri,t.title,t.artist,t.album,t.image_url,t.duration_ms,t.label,t.released,p.fetched_at,
   ROW_NUMBER() OVER (PARTITION BY t.uri ORDER BY p.fetched_at DESC,t.playlist_id,t.position) AS rank
   FROM tracks t JOIN playlists p ON p.account=t.account AND p.id=t.playlist_id
   WHERE t.account=? AND t.uri IN (SELECT value FROM json_each(?))) WHERE rank=1`, account, string(missingJSON))
		if err != nil {
			return nil, err
		}
		err = readRows(rows, func(rows *sql.Rows) error {
			for rows.Next() {
				var t music.Track
				var checked int64
				if err := rows.Scan(&t.URI, &t.Title, &t.Artist, &t.Album, &t.ImageURL, &t.DurationMS, &t.Label, &t.Released, &checked); err != nil {
					return err
				}
				if normalized, ok := objectTrack(t); ok {
					stamp := time.Unix(0, checked).UTC()
					normalized.MetadataCheckedAt = stamp
					out[t.URI] = music.CachedTrack{Track: normalized, CheckedAt: stamp}
				}
			}
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
