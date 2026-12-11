package chat

import "strings"

// FallbackName clearly distinguishes an unknown contact/group from a real name.
func FallbackName(id string) string {
	id = strings.ReplaceAll(Safe(strings.TrimPrefix(id, "whatsapp:")), "\n", " ")
	user, server, _ := strings.Cut(id, "@")
	if server == "s.whatsapp.net" {
		return "+" + user
	}
	suffix := []rune(user)
	if len(suffix) > 6 {
		suffix = suffix[len(suffix)-6:]
	}
	if server == "g.us" {
		return "Unnamed group · " + string(suffix)
	}
	return "Unknown contact · " + string(suffix)
}

// SenderName refreshes existing timeline labels after contact synchronization.
func (b *Book) SenderName(id, name string) {
	name = strings.TrimSpace(strings.ReplaceAll(Safe(name), "\n", " "))
	if name == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for chatID, list := range b.messages {
		for i, m := range list {
			if !m.Mine && m.SenderID == id {
				list[i].Sender = name
			}
		}
		b.messages[chatID] = list
	}
}
