package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const artistPageDDL = `CREATE TABLE IF NOT EXISTS artist_album_pages (account TEXT NOT NULL, artist TEXT NOT NULL, offset INTEGER NOT NULL, payload TEXT NOT NULL, checked_at INTEGER NOT NULL, PRIMARY KEY(account,artist,offset))`

func validArtistPage(account string, p music.AlbumPage) error {
	if account == "" || len(p.ArtistURI) != len("spotify:artist:")+22 || p.ArtistURI[:len("spotify:artist:")] != "spotify:artist:" || p.Offset < 0 || p.Offset > 990 || p.Offset%10 != 0 || len(p.Albums) > 10 || p.CheckedAt.IsZero() || p.CheckedAt.After(time.Now().Add(time.Minute)) {
		return errors.New("library: invalid artist album page")
	}
	if p.Scope != "" && p.Scope != "artist-releases-v1" {
		return errors.New("library: unsupported artist page scope")
	}
	for _, c := range p.ArtistURI[len("spotify:artist:"):] {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		default:
			return errors.New("library: invalid artist URI")
		}
	}
	if p.Complete {
		if p.NextOffset != -1 {
			return errors.New("library: invalid terminal page")
		}
	} else if p.Offset >= 990 || p.NextOffset != p.Offset+10 {
		return errors.New("library: invalid next page")
	}
	for _, album := range p.Albums {
		if len(album.ID) > 256 || len(album.Name) > 4096 || len(album.ImageURL) > 8192 {
			return errors.New("library: invalid album metadata")
		}
	}
	return nil
}

// GetArtistPage returns a verified page; found distinguishes an empty page from no page.
func (s *Store) GetArtistPage(ctx context.Context, account, artist string, offset int) (music.AlbumPage, bool, error) {
	probe := music.AlbumPage{ArtistURI: artist, Offset: offset, NextOffset: -1, Complete: true, CheckedAt: time.Now()}
	if err := validArtistPage(account, probe); err != nil {
		return music.AlbumPage{}, false, err
	}
	if _, err := s.db.ExecContext(ctx, artistPageDDL); err != nil {
		return music.AlbumPage{}, false, err
	}
	var raw string
	var stamp int64
	err := s.db.QueryRowContext(ctx, `SELECT payload,checked_at FROM artist_album_pages WHERE account=? AND artist=? AND offset=?`, account, artist, offset).Scan(&raw, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return music.AlbumPage{}, false, nil
	}
	if err != nil {
		return music.AlbumPage{}, false, err
	}
	var p music.AlbumPage
	if len(raw) > 2<<20 || json.Unmarshal([]byte(raw), &p) != nil {
		return s.discardArtistPage(ctx, account, artist, offset)
	}
	p.CheckedAt = time.Unix(0, stamp).UTC()
	if p.ArtistURI != artist || p.Offset != offset || validArtistPage(account, p) != nil {
		return s.discardArtistPage(ctx, account, artist, offset)
	}
	if p.Albums == nil {
		p.Albums = []music.SavedItem{}
	}
	return p, true, nil
}

// ArtistPageEpoch is the last verified successful page-zero check. Other offsets
// never advance the epoch; a corrupt or future-dated page zero is a cache miss.
func (s *Store) ArtistPageEpoch(ctx context.Context, account, artist string) (time.Time, error) {
	page, found, err := s.GetArtistPage(ctx, account, artist, 0)
	if err != nil || !found {
		return time.Time{}, err
	}
	return page.CheckedAt, nil
}

// discardArtistPage removes only the damaged page, preserving any complete catalog.
func (s *Store) discardArtistPage(ctx context.Context, account, artist string, offset int) (music.AlbumPage, bool, error) {
	_, err := s.db.ExecContext(ctx, `DELETE FROM artist_album_pages WHERE account=? AND artist=? AND offset=?`, account, artist, offset)
	return music.AlbumPage{}, false, err
}

// PutArtistPage atomically replaces only this page, never the complete artist catalog.
// Older requests cannot overwrite a newer checked page, even across Store instances.
func (s *Store) PutArtistPage(ctx context.Context, account string, p music.AlbumPage) error {
	if err := validArtistPage(account, p); err != nil {
		return err
	}
	p.Albums = append([]music.SavedItem{}, p.Albums...)
	for i := range p.Albums {
		p.Albums[i].ArtistIDs = append([]string(nil), p.Albums[i].ArtistIDs...)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(raw) > 2<<20 {
		return errors.New("library: artist page too large")
	}
	if _, err = s.db.ExecContext(ctx, artistPageDDL); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO artist_album_pages(account,artist,offset,payload,checked_at) VALUES(?,?,?,?,?) ON CONFLICT(account,artist,offset) DO UPDATE SET payload=excluded.payload,checked_at=excluded.checked_at WHERE excluded.checked_at>=artist_album_pages.checked_at`, account, p.ArtistURI, p.Offset, string(raw), p.CheckedAt.UnixNano())
	return err
}
