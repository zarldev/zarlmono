// Package lrclib implements the metadata-based LRCLIB lyrics source. Its
// lookup runs only when requested by the music service; the adapter never
// initiates background work or an authorization workflow on its own.
package lrclib

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const maxBody = 1 << 20

// LRCLIB uses the official exact-metadata GET endpoint. HTTPClient is optional.
// Its redirect policy is replaced on a clone so metadata cannot be forwarded.
type LRCLIB struct{ HTTPClient *http.Client }

type lrclibResponse struct {
	ID           int64    `json:"id"`
	TrackName    string   `json:"trackName"`
	ArtistName   string   `json:"artistName"`
	AlbumName    string   `json:"albumName"`
	Duration     *float64 `json:"duration"`
	Instrumental bool     `json:"instrumental"`
	PlainLyrics  string   `json:"plainLyrics"`
	SyncedLyrics string   `json:"syncedLyrics"`
}

func (c *LRCLIB) Lyrics(ctx context.Context, track music.Track) (music.Lyrics, error) {
	var zero music.Lyrics
	artist := track.Artist // Legacy display metadata is used whole, never split into credits.
	for _, credit := range track.Artists {
		if safeURI(credit.URI) && safeText(credit.Name) {
			artist = credit.Name
			break
		}
	}
	if !safeURI(track.URI) || !safeText(track.Title) || !safeText(artist) || track.DurationMS <= 0 || track.DurationMS > 24*60*60*1000 || (track.Album != "" && !safeText(track.Album)) {
		return zero, music.ErrLyricsInvalid
	}
	seconds := (track.DurationMS + 500) / 1000
	q := url.Values{"track_name": {track.Title}, "artist_name": {artist}, "duration": {strconv.FormatInt(seconds, 10)}}
	if track.Album != "" {
		q.Set("album_name", track.Album)
	}
	requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, "https://lrclib.net/api/get?"+q.Encode(), nil)
	if err != nil {
		return zero, music.ErrLyricsInvalid
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "zarlamp/1.0 (+https://lrclib.net)")
	client := http.DefaultClient
	if c != nil && c.HTTPClient != nil {
		client = c.HTTPClient
	}
	copyClient := *client
	copyClient.Jar = nil // Never attach cookies from a caller-provided client.
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := copyClient.Do(req)
	if err != nil {
		return zero, safeRequestFailure(requestCtx, err)
	} // no URL or transport error text
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return zero, music.ErrLyricsUnavailable
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return zero, music.LyricsHTTPError{Status: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	}
	if resp.StatusCode != http.StatusOK {
		return zero, music.LyricsHTTPError{Status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return zero, safeRequestFailure(requestCtx, err)
	}
	if len(body) > maxBody {
		return zero, music.ErrLyricsInvalid
	}
	var data lrclibResponse
	if json.Unmarshal(body, &data) != nil || !equivalent(data.TrackName, track.Title) || !equivalent(data.ArtistName, artist) || (track.Album != "" && data.AlbumName != "" && !equivalent(data.AlbumName, track.Album)) || data.Duration == nil || *data.Duration < 0 || abs(*data.Duration-float64(track.DurationMS)/1000) > 2 {
		return zero, music.ErrLyricsInvalid
	}
	result := music.Lyrics{TrackURI: track.URI, Provider: "LRCLIB", Source: "lrclib", Instrumental: data.Instrumental}
	if data.Instrumental {
		return result, nil
	}
	if data.SyncedLyrics != "" {
		lines, err := ParseLRC(data.SyncedLyrics)
		if err == nil && len(lines) != 0 {
			result.Lines = lines
			result.Synced = true
			return result, nil
		}
	}
	if data.PlainLyrics != "" {
		lines, err := plainLines(data.PlainLyrics)
		if err != nil {
			return zero, err
		}
		if len(lines) != 0 {
			result.Lines = lines
			return result, nil
		}
	}
	return zero, music.ErrLyricsUnavailable
}

func retryAfter(value string) time.Duration {
	d := 60 * time.Second
	if n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
		if n <= 0 {
			return d
		}
		if n > 86400 {
			n = 86400
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		d = time.Until(t)
		if d <= 0 {
			return 60 * time.Second
		}
		if d > 24*time.Hour {
			return 24 * time.Hour
		}
		return d
	}
	return d
}
func abs(n float64) float64 {
	if n < 0 {
		return -n
	}
	return n
}
func equivalent(a, b string) bool {
	return safeText(a) && safeText(b) && strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}
func safeText(s string) bool {
	if len(s) > 1024 || strings.TrimSpace(s) == "" || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Provider-local identities are bound to the result, never sent to LRCLIB.
func safeURI(uri string) bool {
	return uri != "" && len(uri) <= 512 && utf8.ValidString(uri) && strings.IndexFunc(uri, func(r rune) bool { return r <= 32 || r == 127 }) == -1
}

var stampRE = regexp.MustCompile(`^(?:([0-9]{1,2}):)?([0-9]{1,3}):([0-9]{2})(?:\.([0-9]{1,3}))?$`)
var offsetRE = regexp.MustCompile(`^\[offset:([+-]?[0-9]+)\]$`)

func boundedLines(text string) ([]string, error) {
	if !utf8.ValidString(text) {
		return nil, music.ErrLyricsInvalid
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 2000 {
		return nil, music.ErrLyricsInvalid
	}
	for _, line := range lines {
		if len(line) > 8192 {
			return nil, music.ErrLyricsInvalid
		}
		for _, r := range line {
			if r < 32 || r == 127 {
				return nil, music.ErrLyricsInvalid
			}
		}
	}
	return lines, nil
}
func plainLines(text string) ([]music.LyricLine, error) {
	lines, err := boundedLines(text)
	if err != nil {
		return nil, err
	}
	var result []music.LyricLine
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			result = append(result, music.LyricLine{Text: line})
		}
	}
	return result, nil
}
func parseStamp(s string) (int64, bool) {
	match := stampRE.FindStringSubmatch(s)
	if match == nil {
		return 0, false
	}
	h, _ := strconv.ParseInt(match[1], 10, 64)
	m, _ := strconv.ParseInt(match[2], 10, 64)
	sec, _ := strconv.ParseInt(match[3], 10, 64)
	if sec >= 60 || (match[1] != "" && m >= 60) {
		return 0, false
	}
	fraction := match[4] + strings.Repeat("0", 3-len(match[4]))
	ms, _ := strconv.ParseInt(fraction, 10, 64)
	return ((h*60+m)*60+sec)*1000 + ms, true
}

// ParseLRC applies the final offset once to every timestamp, clamping negative
// results to zero; equal timestamps retain their original order.
func ParseLRC(text string) ([]music.LyricLine, error) {
	raw, err := boundedLines(text)
	if err != nil {
		return nil, err
	}
	offset := int64(0)
	var result []music.LyricLine
	for _, line := range raw {
		line = strings.TrimSpace(line)
		if match := offsetRE.FindStringSubmatch(line); match != nil {
			n, err := strconv.ParseInt(match[1], 10, 64)
			if err != nil || n < -86400000 || n > 86400000 {
				return nil, music.ErrLyricsInvalid
			}
			offset = n
			continue
		}
		stamps := []int64{}
		for strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				return nil, music.ErrLyricsInvalid
			}
			stamp, ok := parseStamp(line[1:end])
			if !ok {
				if len(stamps) != 0 && len(line) > 1 && line[1] >= '0' && line[1] <= '9' {
					return nil, music.ErrLyricsInvalid
				}
				break
			}
			stamps = append(stamps, stamp)
			line = line[end+1:]
		}
		if len(stamps) == 0 {
			if len(line) > 1 && line[0] == '[' && line[1] >= '0' && line[1] <= '9' {
				return nil, music.ErrLyricsInvalid
			}
			continue // metadata tags and untimed text are not timed lyrics
		}
		for _, stamp := range stamps {
			result = append(result, music.LyricLine{StartMS: stamp, Text: line})
			if len(result) > 2000 {
				return nil, music.ErrLyricsInvalid
			}
		}
	}
	hasWords := false
	for _, line := range result {
		if strings.TrimSpace(line.Text) != "" {
			hasWords = true
			break
		}
	}
	if !hasWords {
		return nil, nil
	}
	for i := range result {
		result[i].StartMS += offset
		if result[i].StartMS < 0 {
			result[i].StartMS = 0
		}
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].StartMS < result[j].StartMS })
	for i := 0; i+1 < len(result); i++ {
		if result[i+1].StartMS > result[i].StartMS {
			result[i].EndMS = result[i+1].StartMS
		}
	}
	return result, nil
}
