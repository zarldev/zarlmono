package history

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Get retrieves one retained attachment/message by account-qualified identity,
// independently of the provider's bounded in-memory attachment cache.
func (s *Store) Get(ctx context.Context, account, chatID, id string) (Entry, error) {
	var raw, attachment []byte
	err := s.db.QueryRowContext(ctx, `SELECT body,attachment FROM zarlchat_messages WHERE account=? AND chat_id=? AND id=? AND length(body)<=196608 AND (attachment IS NULL OR length(attachment)<=16384)`, account, chatID, id).Scan(&raw, &attachment)
	if err != nil {
		return Entry{}, err
	}
	var doc document
	if json.Unmarshal(raw, &doc) != nil || doc.Message.ID != id || doc.Message.ChatID != chatID {
		return Entry{}, sql.ErrNoRows
	}
	if len(doc.Thumbnail) <= 64<<10 {
		doc.Message.Thumbnail = string(doc.Thumbnail)
	}
	message := clean(decodeMessage(doc.Message))
	if !message.Redacted() {
		message.Reactions, err = s.Reactions(ctx, account, chatID, id)
		if err != nil {
			return Entry{}, err
		}
	}
	if !message.Image && !message.Video {
		attachment = nil
	}
	return Entry{Message: message, Attachment: attachment}, nil
}

// Delete redacts a message even if it is outside the live in-memory window, and
// records a bounded account-scoped tombstone to prevent history-sync resurrection.
func (s *Store) Delete(ctx context.Context, account, chatID, id string) error {
	if account == "" || len(account) > 512 || chatID == "" || len(chatID) > 512 || id == "" || len(id) > 256 {
		return sql.ErrNoRows
	}
	return withTransaction(ctx, s.db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_messages WHERE account=? AND chat_id=? AND id=?`, account, chatID, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_reactions WHERE account=? AND chat_id=? AND message_id=?`, account, chatID, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO zarlchat_revoked(account,chat_id,id) VALUES(?,?,?)`, account, chatID, id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM zarlchat_revoked WHERE rowid IN (SELECT rowid FROM zarlchat_revoked WHERE account=? ORDER BY rowid DESC LIMIT -1 OFFSET 6400)`, account)
		if err != nil {
			return err
		}
		return nil
	})
}

// Revoked reports a retained revocation without loading any message content.
func (s *Store) Revoked(ctx context.Context, account, chatID, id string) (bool, error) {
	var revoked bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM zarlchat_revoked WHERE account=? AND chat_id=? AND id=?)`, account, chatID, id).Scan(&revoked)
	return revoked, err
}
