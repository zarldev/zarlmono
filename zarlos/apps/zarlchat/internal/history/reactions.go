package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

const maxReactionRecords = 16384

func (s *Store) prepareReactions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS zarlchat_reactions(account TEXT NOT NULL,chat_id TEXT NOT NULL,message_id TEXT NOT NULL,sender_id TEXT NOT NULL,text TEXT NOT NULL,at INTEGER NOT NULL,PRIMARY KEY(account,chat_id,message_id,sender_id))`)
	return err
}

func writeReactions(ctx context.Context, tx *sql.Tx, account, chatID, id string, reactions []chat.Reaction) error {
	for _, reaction := range reactions {
		stamp := int64(0)
		if !reaction.At.IsZero() {
			stamp = reaction.At.UnixMilli()
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO zarlchat_reactions(account,chat_id,message_id,sender_id,text,at) VALUES(?,?,?,?,?,?) ON CONFLICT(account,chat_id,message_id,sender_id) DO UPDATE SET text=excluded.text,at=excluded.at WHERE excluded.at>zarlchat_reactions.at OR (excluded.at=zarlchat_reactions.at AND zarlchat_reactions.text<>'' AND (excluded.text='' OR excluded.text>zarlchat_reactions.text))`, account, chatID, id, reaction.SenderID, reaction.Text, stamp)
		if err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_reactions WHERE rowid IN (SELECT rowid FROM zarlchat_reactions WHERE account=? AND chat_id=? AND message_id=? ORDER BY at DESC,sender_id LIMIT -1 OFFSET ?)`, account, chatID, id, chat.MaxReactions)
	return err
}

func pruneReactions(ctx context.Context, tx *sql.Tx, account string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_reactions WHERE rowid IN (SELECT rowid FROM zarlchat_reactions WHERE account=? ORDER BY at DESC,chat_id,message_id,sender_id LIMIT -1 OFFSET ?)`, account, maxReactionRecords)
	return err
}

func reactionTargetAllowed(ctx context.Context, tx *sql.Tx, account, chatID, id string) (bool, error) {
	var revoked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM zarlchat_revoked WHERE account=? AND chat_id=? AND id=?)`, account, chatID, id).Scan(&revoked); err != nil || revoked {
		return false, err
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT body FROM zarlchat_messages WHERE account=? AND chat_id=? AND id=? AND length(body)<=196608`, account, chatID, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil // Reactions may arrive before the original message.
	}
	if err != nil {
		return false, err
	}
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false, fmt.Errorf("decode reaction target: %w", err)
	}
	return !decodeMessage(doc.Message).Redacted(), nil
}

// ApplyReactions durably merges latest actor states, including removals, before or
// after their target arrives. Revoked/private targets remain redacted. Pending
// updates and tombstones share the bounded account retention budget.
func (s *Store) ApplyReactions(ctx context.Context, account, chatID, id string, reactions []chat.Reaction) ([]chat.Reaction, error) {
	if account == "" || len(account) > 512 || chatID == "" || len(chatID) > 512 || id == "" || len(id) > 256 || len(reactions) > chat.MaxReactions {
		return nil, errors.New("invalid reaction identity or page")
	}
	allowed := false
	err := withTransaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		allowed, err = reactionTargetAllowed(ctx, tx, account, chatID, id)
		if err != nil {
			return err
		}
		if !allowed {
			_, err = tx.ExecContext(ctx, `DELETE FROM zarlchat_reactions WHERE account=? AND chat_id=? AND message_id=?`, account, chatID, id)
			return err
		}
		if err = writeReactions(ctx, tx, account, chatID, id, reactions); err != nil {
			return err
		}
		return pruneReactions(ctx, tx, account)
	})
	if err != nil || !allowed {
		return nil, err
	}
	return s.Reactions(ctx, account, chatID, id)
}

func (s *Store) reactionGroups(ctx context.Context, account, chatID, id string) (map[string][]chat.Reaction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT message_id,sender_id,text,at FROM zarlchat_reactions WHERE account=? AND chat_id=? AND (?='' OR message_id=?) AND length(message_id)<=256 AND length(sender_id)<=512 AND length(text)<=256 ORDER BY message_id,sender_id LIMIT ?`, account, chatID, id, id, maxReactionRecords)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make(map[string][]chat.Reaction)
	for rows.Next() {
		var target, sender, text string
		var at int64
		if err := rows.Scan(&target, &sender, &text, &at); err != nil {
			return nil, err
		}
		instant := time.Time{}
		if at != 0 {
			instant = time.UnixMilli(at)
		}
		reaction, err := chat.ParseHistoricalReaction(sender, text, instant)
		if err == nil && target != "" && len(groups[target]) < chat.MaxReactions {
			groups[target] = append(groups[target], reaction)
		}
	}
	return groups, rows.Err()
}

// Reactions returns independent validated latest actor states for one identity.
// An empty slice is a valid result, including for a target that has not arrived.
func (s *Store) Reactions(ctx context.Context, account, chatID, id string) ([]chat.Reaction, error) {
	groups, err := s.reactionGroups(ctx, account, chatID, id)
	return groups[id], err
}

func encodeMessage(m chat.Message) storedMessage {
	return storedMessage{ID: m.ID, ChatID: m.ChatID, Sender: m.Sender, Text: m.Text, Kind: m.Kind, Status: m.Status, At: m.At, Mine: m.Mine, Image: m.Image, SenderID: m.SenderID, Thumbnail: m.Thumbnail, Video: m.Video, Duration: m.Duration}
}

func decodeMessage(m storedMessage) chat.Message {
	return chat.Message{ID: m.ID, ChatID: m.ChatID, Sender: m.Sender, Text: m.Text, Kind: m.Kind, Status: m.Status, At: m.At, Mine: m.Mine, Image: m.Image, SenderID: m.SenderID, Thumbnail: m.Thumbnail, Video: m.Video, Duration: m.Duration}
}
