package ui

// ViewportStart positions the selection above the bottom edge so upcoming rows
// stay visible. At least three rows remain below it in a tall viewport, except
// near the end of the list. Smaller viewports use a proportionally smaller
// margin. Empty viewports start at zero; selections are clamped to the list.
func ViewportStart(total, selected, visible int) int {
	if total <= 0 || visible <= 0 || total <= visible {
		return 0
	}
	selected = max(0, min(selected, total-1))
	margin := min(3, (visible-1)/2)
	return min(max(0, selected-visible+1+margin), total-visible)
}
