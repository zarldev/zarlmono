package chat

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxReactions bounds retained actor states per message, including removals.
const MaxReactions = 128

// Reaction is one actor's latest emoji or removal, ordered by sender timestamp.
// Empty Text is a removal tombstone, not a reaction to display.
// A zero At is an unversioned historical snapshot and never supersedes a
// timestamped update; it is not assigned the time the snapshot was received.
type Reaction struct {
	SenderID string
	Text     string
	At       time.Time
}

// ParseReaction validates external actor/text/timestamp representations without
// turning unsafe or malformed input into a removal. Emoji joiners are preserved.
func ParseReaction(senderID, text string, at time.Time) (Reaction, error) {
	return parseReaction(senderID, text, at, false)
}

// ParseHistoricalReaction accepts a zero time for a snapshot lacking a sender
// timestamp. All actor/text validation remains identical to live reactions.
func ParseHistoricalReaction(senderID, text string, at time.Time) (Reaction, error) {
	return parseReaction(senderID, text, at, true)
}

func parseReaction(senderID, text string, at time.Time, historical bool) (Reaction, error) {
	if senderID == "" || len(senderID) > 512 || !utf8.ValidString(senderID) || Safe(senderID) != senderID || strings.Contains(senderID, "\n") ||
		!utf8.ValidString(text) || len(text) > 256 || utf8.RuneCountInString(text) > 64 || Safe(text) != text || strings.Contains(text, "\n") || (!historical || !at.IsZero()) && at.UnixMilli() <= 0 {
		return Reaction{}, errors.New("invalid reaction")
	}
	return Reaction{SenderID: senderID, Text: text, At: at}, nil
}

// MergeReactions returns independent, bounded actor states. Newer timestamps win;
// ties prefer removals, then lexically greater text for deterministic replay.
func MergeReactions(current, incoming []Reaction) []Reaction {
	merged := slices.Clone(current)
	for _, next := range incoming {
		found := false
		for i, old := range merged {
			if old.SenderID != next.SenderID {
				continue
			}
			found = true
			if next.At.After(old.At) || (next.At.Equal(old.At) && old.Text != "" && (next.Text == "" || next.Text > old.Text)) {
				merged[i] = next
			}
			break
		}
		if !found {
			merged = append(merged, next)
		}
	}
	slices.SortFunc(merged, func(a, b Reaction) int {
		if order := b.At.Compare(a.At); order != 0 {
			return order
		}
		return strings.Compare(a.SenderID, b.SenderID)
	})
	if len(merged) > MaxReactions {
		merged = merged[:MaxReactions]
	}
	slices.SortFunc(merged, func(a, b Reaction) int { return strings.Compare(a.SenderID, b.SenderID) })
	return merged
}

// React merges actor states into a resident target without changing unread counts,
// conversation order, previews or message selection. Missing targets stay absent.
func (b *Book) React(chatID, id string, reactions []Reaction) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.messages[chatID]
	for i, message := range list {
		if message.ID == id && !message.Redacted() {
			message.Reactions = MergeReactions(message.Reactions, reactions)
			list[i] = message
			return
		}
	}
}
