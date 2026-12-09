// Package history stores bounded, account-scoped message history in the private
// application database. The database owner controls encryption and lifecycle.
package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

// withTransaction commits successful work and preserves unexpected rollback errors.
func withTransaction(ctx context.Context, db *sql.DB, apply func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	operationErr := apply(tx)
	if operationErr == nil {
		operationErr = tx.Commit()
	}
	rollbackErr := tx.Rollback()
	if errors.Is(rollbackErr, sql.ErrTxDone) {
		rollbackErr = nil
	}
	return errors.Join(operationErr, rollbackErr)
}

// Entry contains a message plus an optional provider-specific attachment reference.
// Attachment bytes are sensitive and must never appear in diagnostics.
type Entry struct {
	Message    chat.Message
	Attachment []byte
}

// Store borrows a database; it never closes the caller's connection.
type Store struct{ db *sql.DB }

// New constructs a store on an already-open private database.
func New(db *sql.DB) *Store { return &Store{db: db} }

// Prepare creates the history table without changing existing session tables.
func (s *Store) Prepare(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS zarlchat_messages(account TEXT NOT NULL, chat_id TEXT NOT NULL, id TEXT NOT NULL, timestamp INTEGER NOT NULL, body BLOB NOT NULL, attachment BLOB, PRIMARY KEY(account,chat_id,id)); CREATE INDEX IF NOT EXISTS zarlchat_messages_recent ON zarlchat_messages(account,chat_id,timestamp); CREATE TABLE IF NOT EXISTS zarlchat_revoked(account TEXT NOT NULL,chat_id TEXT NOT NULL,id TEXT NOT NULL,PRIMARY KEY(account,chat_id,id))`)
	if err != nil {
		return err
	}
	return s.prepareReactions(ctx)
}

type document struct {
	Message   storedMessage `json:"Message"`
	Thumbnail []byte        `json:"Thumbnail"`
}

type storedMessage struct {
	ID        string    `json:"ID"`
	ChatID    string    `json:"ChatID"`
	Sender    string    `json:"Sender"`
	Text      string    `json:"Text"`
	Kind      string    `json:"Kind"`
	Status    string    `json:"Status"`
	At        time.Time `json:"At"`
	Mine      bool      `json:"Mine"`
	Image     bool      `json:"Image"`
	SenderID  string    `json:"SenderID"`
	Thumbnail string    `json:"Thumbnail"`
	Video     bool      `json:"Video"`
	Duration  uint32    `json:"Duration"`
}

func clean(m chat.Message) chat.Message {
	m.Text = chat.Safe(m.Text)
	m.Sender = chat.Safe(m.Sender)
	if len(m.Thumbnail) > 64<<10 {
		m.Thumbnail = ""
	}
	if m.Redacted() {
		m.Reactions = nil
		m.Thumbnail = ""
		m.Image = false
		m.Video = false
		if m.Kind == "private" {
			m.Text = "[Disappearing / view-once message]"
		} else {
			m.Text = "[Message removed]"
		}
	}
	return m
}

// Put upserts a retained message and limits history to 100 messages per chat and
// 6400 per account. Privacy-mode content and revoked media remain redacted.
func (s *Store) Put(ctx context.Context, account string, entry Entry) error {
	return s.PutBatch(ctx, account, []Entry{entry})
}

// PutBatch commits one bounded history-sync page atomically, avoiding one fsync
// per message while the provider's event queue is delivering historical messages.
func (s *Store) PutBatch(ctx context.Context, account string, entries []Entry) error {
	if account == "" || len(account) > 512 || len(entries) > 100 {
		return errors.New("invalid history page")
	}
	return withTransaction(ctx, s.db, func(tx *sql.Tx) error {
		chats := make(map[string]bool)
		for _, entry := range entries {
			m := clean(entry.Message)
			if m.ID == "" || len(m.ID) > 256 || m.ChatID == "" || len(m.ChatID) > 512 {
				return errors.New("invalid history identity")
			}
			var revoked bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM zarlchat_revoked WHERE account=? AND chat_id=? AND id=?)`, account, m.ChatID, m.ID).Scan(&revoked); err != nil {
				return err
			}
			if revoked {
				continue
			}
			thumbnail := []byte(m.Thumbnail)
			m.Thumbnail = ""
			data, err := json.Marshal(document{encodeMessage(m), thumbnail})
			if err != nil {
				return err
			}
			attachment := entry.Attachment
			if len(attachment) > 16<<10 || (!m.Image && !m.Video) {
				attachment = nil
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO zarlchat_messages(account,chat_id,id,timestamp,body,attachment) VALUES(?,?,?,?,?,?) ON CONFLICT(account,chat_id,id) DO UPDATE SET timestamp=excluded.timestamp,body=excluded.body,attachment=CASE WHEN ? THEN COALESCE(excluded.attachment,zarlchat_messages.attachment) ELSE NULL END`, account, m.ChatID, m.ID, m.At.UnixMilli(), data, attachment, m.Image || m.Video)
			if err != nil {
				return err
			}
			if m.Redacted() {
				if _, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_reactions WHERE account=? AND chat_id=? AND message_id=?`, account, m.ChatID, m.ID); err != nil {
					return err
				}
			} else if len(m.Reactions) > 0 {
				if err := writeReactions(ctx, tx, account, m.ChatID, m.ID, chat.MergeReactions(nil, m.Reactions)); err != nil {
					return err
				}
			}
			chats[m.ChatID] = true
		}
		for id := range chats {
			_, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_messages WHERE rowid IN (SELECT rowid FROM zarlchat_messages WHERE account=? AND chat_id=? ORDER BY timestamp DESC,id DESC LIMIT -1 OFFSET 100)`, account, id)
			if err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_messages WHERE rowid IN (SELECT rowid FROM zarlchat_messages WHERE account=? ORDER BY timestamp DESC,id DESC LIMIT -1 OFFSET 6400)`, account)
		if err != nil {
			return err
		}
		return pruneReactions(ctx, tx, account)
	})
}

// Load returns a chat's retained messages in chronological order. Stored data is
// validated and redacted again at this filesystem input boundary.
func (s *Store) Load(ctx context.Context, account, chatID string) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,body,attachment FROM zarlchat_messages WHERE account=? AND chat_id=? ORDER BY timestamp DESC,id DESC LIMIT 100`, account, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var id string
		var raw, attachment []byte
		if err := rows.Scan(&id, &raw, &attachment); err != nil {
			return nil, err
		}
		if len(raw) > 192<<10 || len(attachment) > 16<<10 {
			continue
		}
		var doc document
		if json.Unmarshal(raw, &doc) != nil || doc.Message.ID != id || doc.Message.ChatID != chatID {
			continue
		}
		if len(doc.Thumbnail) <= 64<<10 {
			doc.Message.Thumbnail = string(doc.Thumbnail)
		}
		m := clean(decodeMessage(doc.Message))
		if !m.Image && !m.Video {
			attachment = nil
		}
		out = append(out, Entry{m, attachment})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	groups, err := s.reactionGroups(ctx, account, chatID, "")
	if err != nil {
		return nil, err
	}
	for i := range out {
		if !out[i].Message.Redacted() {
			out[i].Message.Reactions = groups[out[i].Message.ID]
		}
	}
	return out, nil
}
