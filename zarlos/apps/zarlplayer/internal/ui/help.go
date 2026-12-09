package ui

// Keep the complete reference grouped by input context. Editors deliberately
// retain printable keys; unavailable actions are not advertised as shortcuts.
type shortcutSection struct {
	title string
	lines []string
}

func shortcutReference() []shortcutSection {
	return []shortcutSection{
		{"navigation", []string{
			"Up/Down or j/k move · Enter open or play · Backspace previous page",
			"Tab / Shift-Tab change pane · left/right change Library or Artist focus",
			"Wheel over a list scrolls that pane · selection/focus/playback stay unchanged",
			"Click row select/focus · click selected row again open/play · heading click focus only",
			"Esc/Delete: Artist song focus first, then previous page · Library: Esc clears filter",
			"Ctrl-Q quit · Ctrl-C quit (from any view or input)",
			"ctrl-t theme picker · up/down preview · tab scope · enter save · r inherit · esc cancel",
		}},
		{"connection", []string{
			"bottom-right: ● connected · ○ offline · ◇ demo (offline/no audio)",
			"l Library · c current context · q Queue · s search saved music first, then Spotify catalog",
			"s searches saved music first; / and m → Search use the same local-first workflow",
			"f artwork · m settings/actions · d diagnostics · h Help · Super+Alt+M launch zarlamp",
			"Backspace closes panels/artwork; Help/settings return to artwork",
		}},
		{"views · browsing and artwork", []string{
			"Space play/pause · n next track · p previous track",
			"[ / ] seek backward/forward 5s · + / = / - volume ±5",
			"x shuffle · r repeat · OS media controls also work",
		}},
		{"playback · browsing and artwork", []string{
			"Space play/pause · n next track · p previous track",
		}},
		{"selection · browsing only", []string{
			"a selected item's artist · e enqueue selected track",
			"Ctrl-E queue selected track next, without interrupting current playback",
			"Catalog Search: Tab/Shift-Tab change column · Enter opens artist/album or plays track",
			"t sort artists/albums: a–z · z–a · original order",
			"v hide/show browsing preview",
		}},
		{"lyrics", []string{
			"y spectrum → lyrics → both → None → spectrum (browsing and artwork)",
			"Visible lyrics: PgUp/PgDown page · wheel over lyrics scrolls 3 lines",
			"Synced lyrics follow by default; manual scroll pauses follow · Ctrl-G resumes",
			"m → Lyrics source or earlier/later/reset timing (100ms steps, ±5000ms)",
		}},
		{"settings / actions · m", []string{
			"Connect playback · Authorize saved library · Refresh current view",
			"Mark playlist for weekly validation · Open Spotify URI · Error details",
			"Up/Down or j/k choose · Enter select · Esc back · Home/End first/last",
			"Unavailable entries explain why; opening the menu makes no requests",
			"Authorization requires explicit selection and confirmation; no browser launches",
		}},
		{"panels and diagnostics", []string{
			"Inputs: Enter submit · Esc cancel · Backspace edit; all letters stay text",
			"Help/errors: Enter/Esc/Backspace close · j/k or arrows scroll · PgUp/PgDown page · wheel over body",
			"Artist choices: j/k or arrows choose · Enter open · Esc cancel",
			"Diagnostics: d/Esc/Backspace return · j/k scroll · PgUp/PgDown page · Home top · End follow",
			"q is Queue, never quit; uppercase and function-key shortcuts are retired",
		}},
	}
}

func helpEntries() []string {
	var entries []string
	for _, section := range shortcutReference() {
		entries = append(entries, section.title)
		entries = append(entries, section.lines...)
	}
	return entries
}
