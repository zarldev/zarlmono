package whatsapp

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

var mentionToken = regexp.MustCompile(`@[0-9]+`)

// Resolve only identities explicitly marked as mentions by WhatsApp. Ordinary
// numbers and email addresses must not turn into contact names.
func mentionText(text string, msg *waE2E.Message, name func(types.JID, string) string) string {
	var info *waE2E.ContextInfo
	switch {
	case msg.GetImageMessage() != nil:
		info = msg.GetImageMessage().GetContextInfo()
	case msg.GetVideoMessage() != nil:
		info = msg.GetVideoMessage().GetContextInfo()
	default:
		info = msg.GetExtendedTextMessage().GetContextInfo()
	}
	if len(info.GetMentionedJID()) == 0 || !strings.Contains(text, "@") {
		return text
	}
	names := make(map[string]string)
	for _, raw := range info.GetMentionedJID() {
		jid, err := types.ParseJID(raw)
		if err != nil || jid.User == "" || (jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer) {
			continue
		}
		if resolved := cleanName(name(jid, "")); resolved != "" {
			names["@"+jid.User] = "@" + resolved
		}
	}
	var out strings.Builder
	last := 0
	for _, span := range mentionToken.FindAllStringIndex(text, -1) {
		start, end := span[0], span[1]
		replacement, ok := names[text[start:end]]
		if !ok {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if mentionWord(before) || before == '@' || mentionWord(after) {
			continue
		}
		out.WriteString(text[last:start])
		out.WriteString(replacement)
		last = end
	}
	out.WriteString(text[last:])
	return out.String()
}

// MentionText resolves only explicitly annotated mentions in photo, video, and text messages.
func MentionText(text string, msg *waE2E.Message, name func(types.JID, string) string) string {
	return mentionText(text, msg, name)
}

func mentionWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_'
}
