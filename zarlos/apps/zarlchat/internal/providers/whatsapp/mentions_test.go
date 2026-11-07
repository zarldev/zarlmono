package whatsapp_test

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

type mentionDirectory struct{}

func (mentionDirectory) GetContact(_ context.Context, jid types.JID) (types.ContactInfo, error) {
	if jid.User == "123" {
		return types.ContactInfo{FullName: "Alice Smith"}, nil
	}
	return types.ContactInfo{}, nil
}
func (mentionDirectory) GetPNForLID(context.Context, types.JID) (types.JID, error) {
	return types.NewJID("123", types.DefaultUserServer), nil
}
func (mentionDirectory) GetLIDForPN(context.Context, types.JID) (types.JID, error) {
	return types.JID{}, nil
}

func TestMentionText(t *testing.T) {
	directory := mentionDirectory{}
	ctx := t.Context()
	resolve := func(jid types.JID, push string) string {
		return whatsapp.ResolveContactName(ctx, directory, directory, jid, push)
	}
	for _, tc := range []struct {
		name, text, want string
		ids              []string
	}{
		{"saved name", "Hi @123!", "Hi @Alice Smith!", []string{"123@s.whatsapp.net"}},
		{"LID alias", "Hi @987!", "Hi @Alice Smith!", []string{"987@lid"}},
		{"repeated and multiple", "@123, @987 and @123", "@Alice Smith, @Alice Smith and @Alice Smith", []string{"123@s.whatsapp.net", "987@lid"}},
		{"unknown", "Hi @456", "Hi @456", []string{"456@s.whatsapp.net"}},
		{"not a mention", "Hi @123", "Hi @123", nil},
		{"other identity", "Hi @456", "Hi @456", []string{"123@s.whatsapp.net"}},
		{"whole tokens", "@1234 @123abc x@123.com é@123 @123_ (@123)", "@1234 @123abc x@123.com é@123 @123_ (@Alice Smith)", []string{"123@s.whatsapp.net"}},
		{"invalid identities", "@123", "@123", []string{"bad", "123@g.us", "@s.whatsapp.net"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &waE2E.ContextInfo{MentionedJID: tc.ids}
			for _, msg := range []*waE2E.Message{
				{ExtendedTextMessage: &waE2E.ExtendedTextMessage{ContextInfo: info}},
				{ImageMessage: &waE2E.ImageMessage{ContextInfo: info}},
				{VideoMessage: &waE2E.VideoMessage{ContextInfo: info}},
			} {
				if got := whatsapp.MentionText(tc.text, msg, resolve); got != tc.want {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestMentionTextDoesNotReprocessNames(t *testing.T) {
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{ContextInfo: &waE2E.ContextInfo{
		MentionedJID: []string{"123@s.whatsapp.net", "456@s.whatsapp.net"},
	}}}
	got := whatsapp.MentionText("@123 @456", msg, func(jid types.JID, _ string) string {
		if jid.User == "123" {
			return "Alice @456\x1b\nSmith"
		}
		return "Bob"
	})
	if got != "@Alice @456 Smith @Bob" {
		t.Fatal(got)
	}
}
