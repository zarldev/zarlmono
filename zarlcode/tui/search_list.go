package tui

import "strings"

type searchDocument struct {
	id   string
	text string
}

func newSearchDocument(id string, fields ...string) searchDocument {
	return searchDocument{id: id, text: strings.ToLower(strings.Join(fields, " "))}
}

// searchDocuments returns indexes whose fields contain every normalized query
// token. Source order is preserved.
func searchDocuments(documents []searchDocument, query string) []int {
	tokens := strings.Fields(strings.ToLower(query))
	matches := make([]int, 0, len(documents))
	for index, document := range documents {
		matched := true
		for _, token := range tokens {
			if !strings.Contains(document.text, token) {
				matched = false
				break
			}
		}
		if matched {
			matches = append(matches, index)
		}
	}
	return matches
}

func preserveSearchSelection(documents []searchDocument, matches []int, selectedID string, fallback int) int {
	for cursor, sourceIndex := range matches {
		if documents[sourceIndex].id == selectedID {
			return cursor
		}
	}
	return fallback
}
