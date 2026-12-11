package whatsapp_test

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow/types"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

type directory struct {
	contacts map[types.JID]types.ContactInfo
	pn, lid  types.JID
}

func (d directory) GetContact(_ context.Context, j types.JID) (types.ContactInfo, error) {
	return d.contacts[j], nil
}
func (d directory) GetPNForLID(context.Context, types.JID) (types.JID, error) { return d.pn, nil }
func (d directory) GetLIDForPN(context.Context, types.JID) (types.JID, error) { return d.lid, nil }
func TestNamesPreferAddressBookAcrossAliases(t *testing.T) {
	pn := types.NewJID("4412345", types.DefaultUserServer)
	lid := types.NewJID("98765", types.HiddenUserServer)
	d := directory{map[types.JID]types.ContactInfo{pn: {FullName: "Alice Smith"}, lid: {PushName: "Alice's phone"}}, pn, lid}
	for _, id := range []types.JID{pn, lid} {
		if got := whatsapp.ResolveContactName(t.Context(), d, d, id, "profile name"); got != "Alice Smith" {
			t.Fatalf("%s: %q", id, got)
		}
	}
	d.contacts[pn] = types.ContactInfo{FirstName: "Alice"}
	if got := whatsapp.ResolveContactName(t.Context(), d, d, lid, ""); got != "Alice" {
		t.Fatal(got)
	}
	d.contacts = map[types.JID]types.ContactInfo{}
	if got := whatsapp.ResolveContactName(t.Context(), d, d, lid, "Alice\x1b\nPhone"); got != "Alice Phone" {
		t.Fatal(got)
	}
	if got := whatsapp.ResolveContactName(t.Context(), d, d, lid, ""); got != "" {
		t.Fatalf("invented name: %q", got)
	}
}
