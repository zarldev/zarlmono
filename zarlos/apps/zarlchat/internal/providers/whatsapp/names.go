package whatsapp

import (
	"context"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

// ContactReader supplies locally synced address-book and profile names.
type ContactReader interface {
	GetContact(context.Context, types.JID) (types.ContactInfo, error)
}

// IdentityAliases supplies WhatsApp-confirmed phone-number/LID mappings only.
type IdentityAliases interface {
	GetPNForLID(context.Context, types.JID) (types.JID, error)
	GetLIDForPN(context.Context, types.JID) (types.JID, error)
}

func aliases(ctx context.Context, ids IdentityAliases, jid types.JID) []types.JID {
	jid = jid.ToNonAD()
	out := []types.JID{jid}
	var other types.JID
	var err error
	switch jid.Server {
	case types.HiddenUserServer:
		other, err = ids.GetPNForLID(ctx, jid)
	case types.DefaultUserServer:
		other, err = ids.GetLIDForPN(ctx, jid)
	}
	if err == nil && !other.IsEmpty() && other.ToNonAD() != jid {
		out = append(out, other.ToNonAD())
	}
	return out
}

// ResolveContactName prefers saved names across both aliases, then business and
// profile names. It returns empty when WhatsApp has supplied no name, never an ID
// disguised as a name. No remote lookup is performed by this function.
func ResolveContactName(ctx context.Context, contacts ContactReader, ids IdentityAliases, jid types.JID, push string) string {
	var found []types.ContactInfo
	for _, id := range aliases(ctx, ids, jid) {
		if info, err := contacts.GetContact(ctx, id); err == nil {
			found = append(found, info)
		}
	}
	for _, field := range []func(types.ContactInfo) string{
		func(i types.ContactInfo) string { return i.FullName }, func(i types.ContactInfo) string { return i.FirstName },
		func(i types.ContactInfo) string { return i.BusinessName }, func(i types.ContactInfo) string { return i.PushName },
	} {
		for _, info := range found {
			if name := cleanName(field(info)); name != "" {
				return name
			}
		}
	}
	return cleanName(push)
}
func cleanName(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(chat.Safe(name), "\n", " "))
	r := []rune(name)
	return string(r[:min(len(r), 160)])
}
func (c *Client) personName(jid types.JID, push string) string {
	return ResolveContactName(c.ctx, c.client.Store.Contacts, c.client.Store.LIDs, jid, push)
}
func (c *Client) refreshContact(jid types.JID, push string) {
	if jid.Server == types.GroupServer {
		return
	}
	name := c.personName(jid, push)
	if name == "" {
		return
	}
	for _, alias := range aliases(c.ctx, c.client.Store.LIDs, jid) {
		id := "whatsapp:" + alias.String()
		c.Name(id, name)
		c.SenderName(id, name)
		c.remember(id)
	}
}
func (c *Client) refreshNames() {
	seen := make(map[string]bool)
	for _, conversation := range c.Book.Snapshot().Chats {
		jid, err := types.ParseJID(strings.TrimPrefix(conversation.ID, "whatsapp:"))
		if err != nil {
			continue
		}
		if !conversation.Group {
			c.refreshContact(jid, "")
		}
		for _, m := range c.Book.Messages(conversation.ID) {
			if m.Mine || m.SenderID == "" || seen[m.SenderID] {
				continue
			}
			seen[m.SenderID] = true
			sender, err := types.ParseJID(strings.TrimPrefix(m.SenderID, "whatsapp:"))
			if err == nil {
				c.refreshContact(sender, "")
			}
		}
	}
}

// Group titles are obtained once per explicit connection, not while rendering
// or once per message. The operation belongs to the cancellable Connect command.
func (c *Client) refreshGroups(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	groups, err := c.client.GetJoinedGroups(ctx)
	if err != nil {
		return
	}
	for i, group := range groups {
		if i >= 512 {
			break
		}
		id := c.chatKey(group.JID)
		name := cleanName(group.Name)
		if name == "" {
			continue
		}
		c.mu.Lock()
		c.groupNames[id] = name
		wasCommunity := c.communities[id]
		c.communities[id] = group.IsParent
		store, account := c.assets, c.account
		c.mu.Unlock()
		if group.IsParent && !wasCommunity && store != nil {
			_ = store.Invalidate(ctx, account, chat.MediaRef{Kind: chat.Avatar, PersonID: id})
			c.mu.Lock()
			c.mediaVersion++
			c.mu.Unlock()
		}
		c.Name(id, name)
		c.remember(id)
	}
}
func (c *Client) groupName(id, fallback string) string {
	c.mu.Lock()
	name := c.groupNames[id]
	c.mu.Unlock()
	if name != "" {
		return name
	}
	return cleanName(fallback)
}
