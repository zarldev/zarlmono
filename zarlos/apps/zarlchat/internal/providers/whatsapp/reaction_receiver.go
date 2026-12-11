package whatsapp

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

// ReactionArchive supplies durable actor-state merging and target reconciliation.
type ReactionArchive interface {
	ApplyReactions(context.Context, string, string, string, []chat.Reaction) ([]chat.Reaction, error)
	Reactions(context.Context, string, string, string) ([]chat.Reaction, error)
}

// ReactionReceiver coordinates a resident Book with its account-scoped archive.
// It borrows both owners and starts no workers; callers own operation lifetimes.
type ReactionReceiver struct {
	book    *chat.Book
	archive ReactionArchive
	account string
}

// NewReactionReceiver assembles the account-qualified publication boundary.
func NewReactionReceiver(book *chat.Book, archive ReactionArchive, account string) ReactionReceiver {
	return ReactionReceiver{book: book, archive: archive, account: account}
}

// Apply commits a received update before merging it into any resident target.
// Missing targets are not invented; Publish reconciles pending durable states.
func (r ReactionReceiver) Apply(ctx context.Context, update ReactionUpdate) error {
	return r.Restore(ctx, update.ChatID, update.MessageID, []chat.Reaction{update.Reaction})
}

// Restore merges supplied reaction snapshots without inventing a missing target
// or changing its content, conversation order, preview or unread count.
func (r ReactionReceiver) Restore(ctx context.Context, chatID, id string, embedded []chat.Reaction) error {
	reactions, err := r.archive.ApplyReactions(ctx, r.account, chatID, id, embedded)
	if err != nil {
		return err
	}
	r.book.React(chatID, id, reactions)
	return nil
}

// Publish inserts a target before its final durable reaction read. This ordering
// closes the handoff gap between concurrently arriving history and live updates:
// earlier reactions are read here; later ones can already find the resident target.
// Book's timestamp-aware merge prevents a stale read from undoing a live update.
func (r ReactionReceiver) Publish(ctx context.Context, message chat.Message, name string, group, unread bool, embedded []chat.Reaction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.book.Put(message, name, group, unread)
	if message.Redacted() {
		return nil
	}
	if len(embedded) > 0 {
		if _, err := r.archive.ApplyReactions(ctx, r.account, message.ChatID, message.ID, embedded); err != nil {
			return err
		}
	}
	reactions, err := r.archive.Reactions(ctx, r.account, message.ChatID, message.ID)
	if err != nil {
		return err
	}
	r.book.React(message.ChatID, message.ID, reactions)
	return nil
}
