// Package chat defines the foreground messaging boundary and bounded local view.
package chat

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Message is a provider-qualified timeline entry, retained by the account-scoped archive.
type Message struct {
	ID, ChatID, Sender, Text, Kind, Status string
	At                                     time.Time
	Mine, Image                            bool
	SenderID                               string // Stable provider identity, independent of the display label.
	Thumbnail                              string // Bounded immutable encoded preview, retained with history.
	Video                                  bool
	Duration                               uint32
	Reactions                              []Reaction // Latest per-actor states, including removal tombstones.
}

// Redacted reports a private or removed placeholder that cannot retain content
// metadata such as reactions or attachment references.
func (m Message) Redacted() bool { return m.Kind == "private" || m.Kind == "removed" }

// Conversation identifies one WhatsApp chat, without merging identities.
type Conversation struct {
	ID, Name, Preview string
	At                time.Time
	Unread            int
	Group             bool
	Private           bool // Known disappearing/view-once activity: replies stay on the phone.
}

// State is a credential-free snapshot. QR is a short-lived pairing secret and
// must only be shown in the pairing screen, never logged or persisted.
type State struct {
	Status, QR      string
	Connected, Busy bool
	Chats           []Conversation
	MediaVersion    uint64 // Changes when profile pictures or attachment visibility change.
}

// Backend is the UI's only messaging dependency. Close cancels and joins work.
type Backend interface {
	Snapshot() State
	Messages(string) []Message
	Read(string)
	Connect(context.Context) error
	Send(context.Context, string, string) error
	MediaReader
	Close() error
}

// Safe strips terminal controls, bidi overrides and excess text at the boundary.
// Newlines are retained for messages. Rendering wraps and clips them separately.
func Safe(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.ToValidUTF8(s, "�") {
		if n >= 8000 {
			b.WriteString("…")
			break
		}
		if r == '\n' {
			b.WriteRune(r)
			n++
			continue
		}
		if unicode.IsControl(r) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// Book retains at most 64 chats and 100 messages per chat. Old entries are evicted
// from memory; it is not a persistent archive or a complete unread-count source.
type Book struct {
	mu       sync.RWMutex
	state    State
	chats    map[string]Conversation
	messages map[string][]Message
}

// NewBook constructs an initially disconnected view.
func NewBook() *Book {
	return &Book{state: State{Status: "Disconnected · c to connect"}, chats: make(map[string]Conversation), messages: make(map[string][]Message)}
}

// SetConnection updates status and short-lived QR state atomically.
func (b *Book) SetConnection(status, qr string, connected, busy bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.Status, b.state.QR, b.state.Connected, b.state.Busy = Safe(status), qr, connected, busy
}

// FinishConnectionAttempt releases the busy state without overwriting a newer
// terminal diagnostic, pairing code, or connection result.
func (b *Book) FinishConnectionAttempt() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.Busy = false
}

// Snapshot returns independent conversation values sorted by latest activity.
func (b *Book) Snapshot() State {
	b.mu.RLock()
	defer b.mu.RUnlock()
	s := b.state
	for _, c := range b.chats {
		s.Chats = append(s.Chats, c)
	}
	sort.Slice(s.Chats, func(i, j int) bool {
		if s.Chats[i].At.Equal(s.Chats[j].At) {
			return s.Chats[i].ID < s.Chats[j].ID
		}
		return s.Chats[i].At.After(s.Chats[j].At)
	})
	return s
}

// Messages returns independent timeline values for a chat.
func (b *Book) Messages(id string) []Message {
	b.mu.RLock()
	defer b.mu.RUnlock()
	messages := append([]Message(nil), b.messages[id]...)
	for i := range messages {
		messages[i].Reactions = slices.Clone(messages[i].Reactions)
	}
	return messages
}

// Read clears the local unread counter without sending a read receipt.
func (b *Book) Read(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.chats[id]; ok {
		c.Unread = 0
		b.chats[id] = c
	}
}

// Name records a contact or group title for a known conversation.
func (b *Book) Name(id, name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.chats[id]; ok && name != "" {
		c.Name = strings.ReplaceAll(Safe(name), "\n", " ")
		b.chats[id] = c
	}
}

// Put deduplicates message IDs and limits retained state. Historical messages do
// not increment unread counts. Replays never overwrite a later receipt state.
func (b *Book) Put(m Message, name string, group, unread bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m.Text, m.Sender = Safe(m.Text), strings.ReplaceAll(Safe(m.Sender), "\n", " ")
	m.Reactions = MergeReactions(nil, m.Reactions)
	if m.Redacted() {
		m.Reactions = nil
	}
	if c, ok := b.chats[m.ChatID]; ok && strings.TrimSpace(name) != "" {
		c.Name = strings.ReplaceAll(Safe(name), "\n", " ")
		b.chats[m.ChatID] = c
	}
	list := b.messages[m.ChatID]
	for i, old := range list {
		if old.ID == m.ID {
			if old.Redacted() {
				return
			}
			if old.Status != "" {
				m.Status = old.Status
			}
			if !m.Redacted() {
				m.Reactions = MergeReactions(old.Reactions, m.Reactions)
			}
			list[i] = m
			b.messages[m.ChatID] = list
			return
		}
	}
	if _, ok := b.chats[m.ChatID]; !ok && len(b.chats) >= 64 {
		oldest := ""
		var at time.Time
		for id, c := range b.chats {
			if oldest == "" || c.At.Before(at) {
				oldest, at = id, c.At
			}
		}
		delete(b.chats, oldest)
		delete(b.messages, oldest)
	}
	list = append(list, m)
	sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
	if len(list) > 100 {
		list = append([]Message(nil), list[len(list)-100:]...)
	}
	b.messages[m.ChatID] = list
	c := b.chats[m.ChatID]
	c.ID, c.Group = m.ChatID, group
	if m.Kind == "private" {
		c.Private = true
	}
	if c.Name == "" {
		c.Name = strings.ReplaceAll(Safe(name), "\n", " ")
		if c.Name == "" {
			c.Name = FallbackName(m.ChatID)
		}
	}
	if !m.At.Before(c.At) {
		c.At = m.At
		c.Preview = strings.ReplaceAll(m.Text, "\n", " ")
	}
	if unread && !m.Mine {
		c.Unread++
	}
	b.chats[m.ChatID] = c
}

// Receipt advances outgoing delivery state without regressing read receipts.
func (b *Book) Receipt(chatID, id, status string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.messages[chatID]
	rank := map[string]int{"sending": 0, "uncertain": 1, "sent": 2, "delivered": 3, "read": 4}
	for i, m := range list {
		if m.ID == id && m.Mine && rank[status] >= rank[m.Status] {
			list[i].Status = status
		}
	}
}
