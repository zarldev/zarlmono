package assets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

const preparedVersion = 1
const maxMetadata = 16 << 10

// The image is sampled from the same decoded pixels used to validate ingestion.
func prepareRows(img image.Image) []string { return termimage.Fallback(img, 10, 5) }

type preparedMetadata struct {
	Version      int      `json:"version"`
	SHA256       string   `json:"sha256"`
	PNGSize      int      `json:"pngSize"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	FallbackRows []string `json:"fallbackRows"`
}

func metadataPath(path string) string { return strings.TrimSuffix(path, ".img") + ".meta.json" }
func metadataFor(a music.Artwork) preparedMetadata {
	sum := sha256.Sum256(a.PNG)
	return preparedMetadata{preparedVersion, hex.EncodeToString(sum[:]), len(a.PNG), a.Width, a.Height, a.FallbackRows}
}

// Accept only the exact generated CSI color cells; never replay arbitrary cache-file escapes.
var cellPattern = regexp.MustCompile(`^\x1b\[38;2;([0-9]{1,3});([0-9]{1,3});([0-9]{1,3})m\x1b\[48;2;([0-9]{1,3});([0-9]{1,3});([0-9]{1,3})m▀`)

func validRows(rows []string) bool {
	if len(rows) != 5 {
		return false
	}
	for _, row := range rows {
		if len(row) > 1024 || !strings.HasSuffix(row, "\x1b[0m") {
			return false
		}
		rest := strings.TrimSuffix(row, "\x1b[0m")
		for range 10 {
			match := cellPattern.FindStringSubmatchIndex(rest)
			if match == nil {
				return false
			}
			for n := 2; n < len(match); n += 2 {
				v, err := strconv.Atoi(rest[match[n]:match[n+1]])
				if err != nil || v > 255 {
					return false
				}
			}
			rest = rest[match[1]:]
		}
		if rest != "" {
			return false
		}
	}
	return true
}

func readPrepared(path, id string, data []byte) (music.Artwork, bool) {
	if len(data) < 8 || !bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")) {
		return music.Artwork{}, false
	}
	info, err := os.Lstat(metadataPath(path))
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxMetadata {
		return music.Artwork{}, false
	}
	raw, err := os.ReadFile(metadataPath(path))
	if err != nil || len(raw) > maxMetadata {
		return music.Artwork{}, false
	}
	var m preparedMetadata
	if json.Unmarshal(raw, &m) != nil || m.Version != preparedVersion || m.PNGSize != len(data) || len(data) > maxImage || m.Width <= 0 || m.Height <= 0 || m.Width > 2048 || m.Height > 2048 || int64(m.Width)*int64(m.Height) > 4_000_000 || !validRows(m.FallbackRows) {
		return music.Artwork{}, false
	}
	sum := sha256.Sum256(data)
	if m.SHA256 != hex.EncodeToString(sum[:]) {
		return music.Artwork{}, false
	}
	return music.Artwork{ID: id, PNG: data, Width: m.Width, Height: m.Height, FallbackRows: m.FallbackRows, PreparedVersion: preparedVersion}, true
}
