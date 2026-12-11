package whatsapp

import (
	"context"
	"database/sql"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

// Only identifiers, display names and timestamps persist here. Never message
// previews, content, attachment keys, QR codes or unread counts. Account scoping
// prevents a newly linked account from inheriting another account's metadata.
func prepareMetadata(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS zarlchat_conversations (account TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, is_group INTEGER NOT NULL, private INTEGER NOT NULL, at INTEGER NOT NULL, PRIMARY KEY(account,id))`)
	return err
}
func (c *Client) loadMetadata() {
	if c.client.Store.ID == nil {
		return
	}
	c.mu.Lock()
	if c.metadataLoaded {
		c.mu.Unlock()
		return
	}
	c.metadataLoaded = true
	c.mu.Unlock()
	account := c.client.Store.ID.ToNonAD().String()
	rows, err := c.db.QueryContext(c.ctx, `SELECT id,name,is_group,private,at FROM zarlchat_conversations WHERE account=? ORDER BY at DESC LIMIT 64`, account)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	var conversations []chat.Conversation
	for rows.Next() {
		var item chat.Conversation
		var timestamp int64
		if rows.Scan(&item.ID, &item.Name, &item.Group, &item.Private, &timestamp) != nil {
			_ = rows.Close()
			return
		}
		item.At = time.Unix(timestamp, 0)
		conversations = append(conversations, item)
	}
	if rows.Err() != nil {
		_ = rows.Close()
		return
	}
	if rows.Close() != nil {
		return
	} // Release the sole SQLite connection before reading message rows.
	for i := len(conversations) - 1; i >= 0; i-- {
		item := conversations[i]
		c.RestoreConversation(item)
		entries, err := c.archive.Load(c.ctx, account, item.ID)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Message.Mine && entry.Message.Status == "sending" {
				entry.Message.Status = "uncertain"
			}
			c.Put(entry.Message, "", item.Group, false)
			c.restoreAttachment(item.ID+"\x00"+entry.Message.ID, entry)
		}
	}
}
func (c *Client) remember(id string) {
	if c.client.Store.ID == nil {
		return
	}
	account := c.client.Store.ID.ToNonAD().String()
	for _, item := range c.Book.Snapshot().Chats {
		if item.ID != id {
			continue
		}
		_, err := c.db.ExecContext(c.ctx, `INSERT INTO zarlchat_conversations(account,id,name,is_group,private,at) VALUES(?,?,?,?,?,?) ON CONFLICT(account,id) DO UPDATE SET name=excluded.name,is_group=excluded.is_group,private=MAX(private,excluded.private),at=MAX(at,excluded.at)`, account, item.ID, item.Name, item.Group, item.Private, item.At.Unix())
		if err != nil {
			return
		}
		_, _ = c.db.ExecContext(c.ctx, `DELETE FROM zarlchat_conversations WHERE account=? AND id NOT IN (SELECT id FROM zarlchat_conversations WHERE account=? ORDER BY at DESC LIMIT 64)`, account, account)
		return
	}
}
