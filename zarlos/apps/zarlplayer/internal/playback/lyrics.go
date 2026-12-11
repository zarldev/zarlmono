package playback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/devgianlu/go-librespot/spclient"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const lyricsBodyLimit = 2 << 20
const lyricsLineLimit = 8192
const lyricsLinesLimit = 2000

// Lyrics fetches only Spotify's native color-lyrics endpoint for a track on
// the currently connected account. No session or audio lock is held over I/O.
func (e *Engine) Lyrics(ctx context.Context, uri string) (music.Lyrics, error) {
	if _, ok := lyricsTrackID(uri); !ok {
		return music.Lyrics{}, music.ErrLyricsUnsupported
	}
	ctx, release := e.metadataContext(ctx)
	defer release()
	if err := ctx.Err(); err != nil {
		return music.Lyrics{}, err
	}
	e.mu.RLock()
	s, ready, account, closed := e.session, e.state.Ready, e.state.Account, e.closed
	var sp *spclient.Spclient
	if s != nil && ready && account != "" && !closed {
		sp = s.Spclient()
	}
	e.mu.RUnlock()
	if sp == nil {
		return music.Lyrics{}, errNotConnected
	}
	return FetchLyricsFrom(ctx, sp, uri)
}

func lyricsTrackID(uri string) (string, bool) {
	const prefix = "spotify:track:"
	if !strings.HasPrefix(uri, prefix) || len(uri) != len(prefix)+22 {
		return "", false
	}
	id := uri[len(prefix):]
	for i := range len(id) {
		c := id[i]
		if c < '0' || c > '9' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return "", false
		}
	}
	return id, true
}

// FetchLyricsFrom reads and decodes lyrics through an authenticated provider client.
// It does not require an Engine session and keeps provider failures redacted.
func FetchLyricsFrom(ctx context.Context, sp *spclient.Spclient, uri string) (music.Lyrics, error) {
	id, ok := lyricsTrackID(uri)
	if !ok {
		return music.Lyrics{}, music.ErrLyricsUnsupported
	}
	if sp == nil {
		return music.Lyrics{}, errNotConnected
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := sp.Request(ctx, http.MethodGet, "/color-lyrics/v2/track/"+id, nil, http.Header{"Accept": {"application/json"}}, nil)
	if err != nil {
		if ctx.Err() != nil {
			return music.Lyrics{}, ctx.Err()
		}
		return music.Lyrics{}, errors.New("lyrics request failed")
	}
	if resp == nil {
		return music.Lyrics{}, errors.New("lyrics request failed")
	}
	if resp.Body != nil {
		defer resp.Body.Close()
	}
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusNotFound:
		return music.Lyrics{}, music.ErrLyricsUnavailable
	case http.StatusOK:
		// Decode below.
	default:
		return music.Lyrics{}, music.LyricsHTTPError{Status: resp.StatusCode, RetryAfter: lyricsRetryAfter(resp.Header.Get("Retry-After"))}
	}
	if resp.Body == nil {
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, lyricsBodyLimit+1))
	if err != nil {
		if ctx.Err() != nil {
			return music.Lyrics{}, ctx.Err()
		}
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	if len(body) > lyricsBodyLimit {
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	return parseLyrics(body, uri)
}

func lyricsRetryAfter(raw string) time.Duration {
	const capDelay = 24 * time.Hour
	if n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil {
		if n <= 0 {
			return 0
		}
		if n >= int64(capDelay/time.Second) {
			return capDelay
		}
		return time.Duration(n) * time.Second
	}
	if date, err := http.ParseTime(raw); err == nil {
		d := time.Until(date)
		if d < 0 {
			return 0
		}
		if d > capDelay {
			return capDelay
		}
		return d
	}
	return 0
}

func parseLyrics(body []byte, uri string) (music.Lyrics, error) {
	var payload struct {
		Lyrics *struct {
			SyncType            string `json:"syncType"`
			Language            string `json:"language"`
			ProviderDisplayName string `json:"providerDisplayName"`
			Provider            string `json:"provider"`
			Lines               []struct {
				Start *string `json:"startTimeMs"`
				End   *string `json:"endTimeMs"`
				Words *string `json:"words"`
			} `json:"lines"`
		} `json:"lyrics"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if dec.Decode(&payload) != nil || dec.Decode(new(any)) != io.EOF {
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	if payload.Lyrics == nil || len(payload.Lyrics.Lines) == 0 {
		return music.Lyrics{}, music.ErrLyricsUnavailable
	}
	l := payload.Lyrics
	if len(l.Lines) > lyricsLinesLimit || !lyricsSafeText(l.Language, 256) || !lyricsSafeText(l.Provider, 256) || !lyricsSafeText(l.ProviderDisplayName, 256) {
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	result := music.Lyrics{TrackURI: uri, Language: l.Language, Provider: l.ProviderDisplayName, Lines: make([]music.LyricLine, 0, len(l.Lines))}
	if result.Provider == "" {
		result.Provider = l.Provider
	}
	switch l.SyncType {
	case "LINE_SYNCED":
		result.Synced = true
	case "UNSYNCED":
	default:
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	var prev int64
	var hasText bool
	for i, line := range l.Lines {
		if line.Words == nil || !lyricsSafeText(*line.Words, lyricsLineLimit) {
			return music.Lyrics{}, music.ErrLyricsInvalid
		}
		if strings.TrimSpace(*line.Words) != "" {
			hasText = true
		}
		item := music.LyricLine{Text: *line.Words}
		if result.Synced {
			if line.Start == nil {
				return music.Lyrics{}, music.ErrLyricsInvalid
			}
			start, err := strconv.ParseInt(*line.Start, 10, 64)
			if err != nil || start < 0 || (i > 0 && start < prev) {
				return music.Lyrics{}, music.ErrLyricsInvalid
			}
			item.StartMS = start
			prev = start
			if line.End != nil && *line.End != "" {
				end, err := strconv.ParseInt(*line.End, 10, 64)
				if err != nil || end < 0 || (end != 0 && end < start) {
					return music.Lyrics{}, music.ErrLyricsInvalid
				}
				item.EndMS = end
			}
		}
		result.Lines = append(result.Lines, item)
	}
	if !hasText {
		return music.Lyrics{}, music.ErrLyricsUnavailable
	}
	return result, nil
}

func lyricsSafeText(s string, limit int) bool {
	if len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
