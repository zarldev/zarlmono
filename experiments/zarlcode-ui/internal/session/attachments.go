package session

import (
	"context"
	"errors"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

var errImageInput = errors.New("selected route does not support image input")

// SendWithAttachments starts a turn with a prompt and UI-validated inline
// images. It snapshots the parts on admission and never queues them. With no
// images it behaves like Send. A refusal leaves the caller's draft untouched.
func (t *Thread) SendWithAttachments(ctx context.Context, setup Launch, prompt string, parts []llm.ContentPart) bool {
	if len(parts) == 0 {
		return t.Send(ctx, setup, prompt)
	}
	if t.Busy() || strings.TrimSpace(prompt) == "" {
		return false
	}
	for _, part := range parts {
		if part.Type != llm.ContentTypeImage || part.Image == nil || part.Image.DataURI == "" || !strings.HasPrefix(part.Image.MIMEType, "image/") || part.Image.URL != "" {
			return false
		}
	}
	if t.live == nil {
		return t.begin(ctx, setup, prompt, llm.CloneContentParts(parts), nil)
	}
	// Atomically exclude existing queue entries (including MCP notifications)
	// and other dispatches, without excluding detached managed processes.
	slot, err := t.live.ReserveTurn()
	if err != nil {
		return false
	}
	if !t.host.supportsImages() || !t.begin(ctx, setup, prompt, llm.CloneContentParts(parts), slot) {
		slot.Release()
		return false
	}
	return true
}

// Retry resubmits the last failed turn as a new turn, with the original prompt
// and images. Retry does not roll back partial work retained by the harness.
func (t *Thread) Retry(ctx context.Context, setup Launch) bool {
	if t.host == nil || t.failure == nil {
		return false
	}
	return t.SendWithAttachments(ctx, setup, t.prompt, t.failedAttachments)
}

// ImageCountAt reports the attachment count for a zero-based user message in
// the visible transcript. Non-user, out-of-range and unrecorded rows return zero.
func (t *Thread) ImageCountAt(message int) int { return t.imageCounts[message] }

func (t *Thread) appendUser(prompt string, imageCount int) {
	if imageCount != 0 {
		if t.imageCounts == nil {
			t.imageCounts = make(map[int]int)
		}
		t.imageCounts[len(t.history)] = imageCount
	}
	t.history = append(t.history, message{"you", prompt})
}

func attachmentMetadata(parts []llm.ContentPart) []transcript.Attachment {
	attachments := make([]transcript.Attachment, len(parts))
	for i, part := range parts {
		// ContentPart carries no original filename. Never store a data URI or
		// local path in the human-readable transcript.
		attachments[i] = transcript.Attachment{Name: "Image", MIMEType: part.Image.MIMEType}
	}
	return attachments
}

func (r *runtime) supportsImages() bool {
	target := r.live.RunTarget()
	if facts := target.Facts; facts != nil {
		surface := facts.Resolution.Descriptor.Surfaces[facts.SelectedProtocol]
		if surface.Support == llm.Supports.SUPPORTUNSUPPORTED || surface.Modalities.Input.Image == llm.Supports.SUPPORTUNSUPPORTED {
			return false
		}
		if surface.Support == llm.Supports.SUPPORTSUPPORTED && surface.Modalities.Input.Image == llm.Supports.SUPPORTSUPPORTED {
			return true
		}
	}
	// v0.27.0 does not ordinarily resolve an effective model surface while
	// preparing a target. Use the released offline capability view for known
	// adapters; an unknown route without affirmative evidence is not safe.
	return r.settings.Registry.ResolveCapabilitiesCached(target.Spec.Name, target.Model).SupportsVision
}
