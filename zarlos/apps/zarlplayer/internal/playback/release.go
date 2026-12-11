package playback

import (
	"fmt"
	"time"

	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
)

// metadataRelease formats only the precision actually provided by the album.
func metadataRelease(d *metadata.Date) string {
	if d == nil || d.Year == nil || d.GetYear() < 1 || d.GetYear() > 9999 {
		return ""
	}
	year := int(d.GetYear())
	if d.Month == nil {
		if d.Day != nil {
			return ""
		}
		return fmt.Sprintf("%04d", year)
	}
	month := int(d.GetMonth())
	if month < 1 || month > 12 {
		return ""
	}
	if d.Day == nil {
		return fmt.Sprintf("%04d-%02d", year, month)
	}
	day := int(d.GetDay())
	if day < 1 || day > 31 || time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).Day() != day || time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).Month() != time.Month(month) {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, month, day)
}
