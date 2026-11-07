package whatsapp

import (
	"context"
	"errors"
)

func (c *Client) attachment(ctx context.Context, chatID, msgID string, video bool) ([]byte, error) {
	if c.client.Store.ID == nil {
		return nil, errors.New("not linked")
	}
	revoked, err := c.archive.Revoked(ctx, c.client.Store.ID.ToNonAD().String(), chatID, msgID)
	if err != nil || revoked {
		return nil, errors.New("attachment unavailable on this device")
	}
	key := chatID + "\x00" + msgID
	c.mu.Lock()
	raw := c.media[key]
	if video {
		raw = c.videos[key]
	}
	c.mu.Unlock()
	if len(raw) > 0 {
		return raw, nil
	}
	entry, err := c.archive.Get(ctx, c.client.Store.ID.ToNonAD().String(), chatID, msgID)
	if err != nil || len(entry.Attachment) == 0 || (video && !entry.Message.Video) || (!video && !entry.Message.Image) {
		return nil, errors.New("attachment unavailable on this device")
	}
	c.restoreAttachment(key, entry)
	return entry.Attachment, nil
}
