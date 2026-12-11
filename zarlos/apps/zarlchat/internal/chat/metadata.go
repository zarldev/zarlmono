package chat

import "strings"

// RestoreConversation loads metadata only, without inventing message history or
// unread counts. Existing live conversations take precedence over restored data.
func (b *Book) RestoreConversation(c Conversation) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.chats[c.ID]; ok {
		return
	}
	if len(b.chats) >= 64 {
		return
	}
	c.Name = strings.ReplaceAll(Safe(c.Name), "\n", " ")
	if c.Name == "" || c.Name == c.ID || c.Name == strings.TrimPrefix(c.ID, "whatsapp:") {
		c.Name = FallbackName(c.ID)
	}
	c.Preview = ""
	c.Unread = 0
	b.chats[c.ID] = c
}

// Remove erases a locally retained message after a provider revocation. It leaves
// a visible tombstone so a disappearing message cannot be restored by a replay.
func (b *Book) Remove(chatID, id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.messages[chatID]
	for i, m := range list {
		if m.ID == id {
			list[i].Text = "[Message removed · check phone]"
			list[i].Image = false
			list[i].Video = false
			list[i].Thumbnail = ""
			list[i].Kind = "removed"
			list[i].Reactions = nil
		}
	}
	if c, ok := b.chats[chatID]; ok {
		c.Preview = "Message removed"
		b.chats[chatID] = c
	}
}

// MarkPrivate prevents replies when a provider reports disappearing messages.
// The conservative flag persists with conversation metadata until the profile
// is replaced; this first version does not negotiate expiration settings.
func (b *Book) MarkPrivate(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.chats[id]; ok {
		c.Private = true
		b.chats[id] = c
	}
}
