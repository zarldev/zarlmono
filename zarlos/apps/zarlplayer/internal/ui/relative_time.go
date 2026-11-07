package ui

import (
	"fmt"
	"time"
)

// relativeAdded uses approximate 30-day months and 365-day years. It is pure:
// callers supply one clock sample so all rows in a draw agree at boundaries.
func relativeAdded(added, now time.Time) string {
	if added.IsZero() {
		return "—"
	}
	future := added.After(now)
	earlier, later := added, now
	if future {
		earlier, later = now, added
	}
	seconds := later.Unix() - earlier.Unix()
	if later.Nanosecond() < earlier.Nanosecond() {
		seconds--
	}
	if seconds < 60 {
		return "just now"
	}
	var quantity int64
	var unit string
	switch {
	case seconds < 3600:
		quantity, unit = seconds/60, "m"
	case seconds < 86400:
		quantity, unit = seconds/3600, "h"
	case seconds < 7*86400:
		quantity, unit = seconds/86400, "d"
	case seconds < 30*86400:
		quantity, unit = seconds/(7*86400), "w"
	case seconds < 365*86400:
		quantity, unit = seconds/(30*86400), "mo"
	default:
		quantity, unit = seconds/(365*86400), "y"
	}
	if quantity > 9999 {
		quantity = 9999 // Keep even extreme timestamps within ten terminal cells.
	}
	if future {
		return fmt.Sprintf("in %d%s", quantity, unit)
	}
	return fmt.Sprintf("%d%s ago", quantity, unit)
}
