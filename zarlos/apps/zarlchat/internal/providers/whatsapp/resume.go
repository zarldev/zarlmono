package whatsapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
)

var errNoSession = errors.New("no linked session")

// Resume connects only an existing linked device. Missing/expired profiles never
// create a new identity or open a QR pairing flow. Fresh linking remains explicit.
func (c *Client) Resume(ctx context.Context) error {
	if !c.begin() {
		return context.Canceled
	}
	defer c.wg.Done()
	if _, err := os.Lstat(filepath.Join(c.dir, "session.db")); os.IsNotExist(err) {
		c.SetConnection("Not linked · c to link WhatsApp", "", false, false)
		return nil
	} else if err != nil {
		return errors.New("saved session unavailable")
	}
	c.mu.Lock()
	c.resumeOnly = true
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.resumeOnly = false; c.mu.Unlock() }()
	err := c.Connect(ctx)
	if errors.Is(err, errNoSession) {
		c.SetConnection("Not linked · c to link WhatsApp", "", false, false)
		return nil
	}
	return err
}
func (c *Client) record(chatID, msgID string) {
	if c.client.Store.ID == nil {
		return
	}
	account := c.client.Store.ID.ToNonAD().String()
	for _, m := range c.Book.Messages(chatID) {
		if m.ID != msgID {
			continue
		}
		key := chatID + "\x00" + msgID
		c.mu.Lock()
		attachment := c.media[key]
		if m.Video {
			attachment = c.videos[key]
		}
		c.mu.Unlock()
		if err := c.archive.Put(c.ctx, account, history.Entry{Message: m, Attachment: attachment}); err != nil && c.ctx.Err() == nil {
			c.SetConnection("History save unavailable · check profile storage", "", c.client.IsLoggedIn(), false)
		}
		return
	}
}
func (c *Client) restoreAttachment(key string, entry history.Entry) {
	if len(entry.Attachment) == 0 || (!entry.Message.Image && !entry.Message.Video) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.media[key]; ok {
		return
	}
	if _, ok := c.videos[key]; ok {
		return
	}
	if entry.Message.Video {
		c.videos[key] = entry.Attachment
	} else {
		c.media[key] = entry.Attachment
	}
	c.mediaOrder = append(c.mediaOrder, key)
	for len(c.mediaOrder) > 256 {
		old := c.mediaOrder[0]
		c.mediaOrder = c.mediaOrder[1:]
		delete(c.media, old)
		delete(c.videos, old)
	}
}

func (c *Client) recordChat(chatID string) {
	if c.client.Store.ID == nil {
		return
	}
	account := c.client.Store.ID.ToNonAD().String()
	messages := c.Book.Messages(chatID)
	entries := make([]history.Entry, 0, len(messages))
	c.mu.Lock()
	for _, m := range messages {
		key := chatID + "\x00" + m.ID
		attachment := c.media[key]
		if m.Video {
			attachment = c.videos[key]
		}
		entries = append(entries, history.Entry{Message: m, Attachment: attachment})
	}
	c.mu.Unlock()
	if err := c.archive.PutBatch(c.ctx, account, entries); err != nil && c.ctx.Err() == nil {
		c.SetConnection("History save unavailable · check profile storage", "", c.client.IsLoggedIn(), false)
	}
}
