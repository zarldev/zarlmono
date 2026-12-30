package session_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func imageLaunch(t *testing.T, client provider) session.Launch {
	t.Helper()
	cfg := setup(t, client)
	prepare := cfg.Prepare
	cfg.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		s, target, err := prepare(ctx, root)
		// Only completion is scripted. Use the release's real vision and
		// continuation rules for a known multimodal route.
		target.Spec = engine.ProviderSpec{Name: "openai", Model: "gpt-4o"}
		return s, target, err
	}
	return cfg
}

func pixelPart(t *testing.T, pixel color.NRGBA) llm.ContentPart {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.SetNRGBA(0, 0, pixel)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return llm.ImagePartFromDataURI("data:image/png;base64,"+base64.StdEncoding.EncodeToString(buf.Bytes()), "image/png")
}

func assertRequestImages(t *testing.T, req []llm.Message, prompt string, colors ...color.NRGBA) {
	t.Helper()
	i := slices.IndexFunc(req, func(m llm.Message) bool { return m.Role == llm.RoleUser && m.Content == prompt })
	if i == -1 {
		t.Fatalf("provider request has no user message %q", prompt)
	}
	assertImageMessage(t, req[i], prompt, colors...)
}

func assertImageMessage(t *testing.T, msg llm.Message, prompt string, colors ...color.NRGBA) {
	t.Helper()
	if msg.Role != llm.RoleUser || msg.Content != prompt || len(msg.Parts) != len(colors)+1 || msg.Parts[0] != llm.TextPart(prompt) {
		t.Fatalf("expected prompt %q and %d image parts in the provider request; role=%s, text=%q, parts=%d", prompt, len(colors), msg.Role, msg.Content, len(msg.Parts))
	}
	for i, pixel := range colors {
		part := msg.Parts[i+1]
		if part.Type != llm.ContentTypeImage || part.Image == nil || part.Image.MIMEType != "image/png" {
			t.Fatalf("part %d is not an inline PNG", i+1)
		}
		data, ok := strings.CutPrefix(part.Image.DataURI, "data:image/png;base64,")
		if !ok {
			t.Fatal("image has no inline PNG payload")
		}
		img, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
		if err != nil {
			t.Fatal(err)
		}
		if got := color.NRGBAModel.Convert(img.At(0, 0)); got != pixel {
			t.Fatalf("provider pixel %d = %v, want %v", i, got, pixel)
		}
	}
}

func assertTextMessage(t *testing.T, messages []llm.Message, prompt string) {
	t.Helper()
	if len(messages) == 0 {
		t.Fatal("missing provider messages")
	}
	m := messages[len(messages)-1]
	if m.Role != llm.RoleUser || m.Content != prompt || len(m.Parts) != 0 {
		t.Fatalf("expected a text-only turn for %q; role=%s, text=%q, parts=%d", prompt, m.Role, m.Content, len(m.Parts))
	}
}

func assertTranscriptImages(t *testing.T, thread *session.Thread, prompt string, counts ...int) {
	t.Helper()
	var got []int
	for i := range thread.Len() {
		role, text := thread.Message(i)
		count := thread.ImageCountAt(i)
		if strings.Contains(text, "data:image/") || (role != "you" && count != 0) {
			t.Fatalf("row %d exposes media outside a user image count", i)
		}
		if role == "you" && text == prompt {
			got = append(got, count)
		}
	}
	if !slices.Equal(got, counts) || thread.ImageCountAt(-1) != 0 || thread.ImageCountAt(thread.Len()) != 0 {
		t.Fatalf("image counts for %q = %v, want %v", prompt, got, counts)
	}
}

func TestImageTurnRetriesExactPixels(t *testing.T) {
	red, blue := color.NRGBA{R: 233, A: 255}, color.NRGBA{B: 199, A: 255}
	parts := []llm.ContentPart{pixelPart(t, red), pixelPart(t, blue)}
	original := llm.CloneContentParts(parts)
	var calls [][]llm.Message
	cfg := imageLaunch(t, func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		calls = append(calls, llm.CloneMessages(req.Messages))
		return func(yield func(llm.CompletionChunk, error) bool) {
			if len(calls) == 1 {
				yield(llm.CompletionChunk{}, llm.ErrModelNotSupported)
				return
			}
			yield(llm.CompletionChunk{Content: "answer"}, nil)
		}
	})
	var thread session.Thread
	t.Cleanup(thread.Close)
	const prompt = "Which pixels are shown?"
	if thread.Retry(t.Context(), cfg) || !thread.SendWithAttachments(t.Context(), cfg, prompt, parts) {
		t.Fatal("image turn admission")
	}
	assertTranscriptImages(t, &thread, prompt, 2)
	// The composer owns its parts and may discard or edit them immediately.
	parts[0].Image.DataURI = "mutated"
	parts[1] = llm.TextPart("mutated")
	settle(t, &thread)
	if thread.FailedPrompt() != prompt || !thread.Retry(t.Context(), cfg) {
		t.Fatalf("image retry unavailable: %s", thread.Status())
	}
	settle(t, &thread)
	if thread.Status() != "ready" || thread.Retry(t.Context(), cfg) || len(calls) != 2 {
		t.Fatalf("retry did not settle: %s, %d requests", thread.Status(), len(calls))
	}
	for _, messages := range calls {
		last := messages[len(messages)-1]
		assertImageMessage(t, last, prompt, red, blue)
		for i, part := range original {
			if *last.Parts[i+1].Image != *part.Image {
				t.Fatal("attachment changed between submission and retry")
			}
		}
	}
	// Even a new text submission with exactly the same text has no new parts.
	if !thread.Send(t.Context(), cfg, prompt) {
		t.Fatal("text follow-up not admitted")
	}
	settle(t, &thread)
	if len(calls) != 3 || thread.Status() != "ready" {
		t.Fatalf("text follow-up did not settle: %s, %d requests", thread.Status(), len(calls))
	}
	assertTextMessage(t, calls[2], prompt)
	assertTranscriptImages(t, &thread, prompt, 2, 2, 0)
}

func TestImageTurnPersistsMetadataAndContext(t *testing.T) {
	green := color.NRGBA{G: 121, A: 255}
	part := pixelPart(t, green)
	var messages []llm.Message
	cfg := imageLaunch(t, func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		messages = llm.CloneMessages(req.Messages)
		return func(yield func(llm.CompletionChunk, error) bool) { yield(llm.CompletionChunk{Content: "answer"}, nil) }
	})
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	cfg.Store = store
	var thread session.Thread
	t.Cleanup(thread.Close)
	const prompt = "Inspect the attached image"
	if !thread.SendWithAttachments(t.Context(), cfg, prompt, []llm.ContentPart{part}) {
		t.Fatal("image turn not admitted")
	}
	settle(t, &thread)
	assertRequestImages(t, messages, prompt, green)
	id := thread.SavedID()
	if id == "" {
		t.Fatal("image continuation not saved")
	}
	state, err := store.GetSessionResumeState(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.PrepareSavedSession(state, id, cfg.Root)
	if err != nil {
		t.Fatal(err)
	}
	entries := prepared.Snapshot().Transcript.Entries()
	i := slices.IndexFunc(entries, func(entry transcript.Entry) bool { return entry.Kind == transcript.EntryKinds.ENTRYUSERMESSAGE })
	if i < 0 || entries[i].Payload.Text != prompt || !slices.Equal(entries[i].Payload.Attachments, []transcript.Attachment{{Name: "Image", MIMEType: "image/png"}}) {
		t.Fatal("durable transcript does not contain the prompt and metadata only")
	}
	thread.Close()
	resumed, draft, err := session.Resume(t.Context(), cfg, id)
	if err != nil || draft != "" {
		t.Fatalf("resume image conversation: draft=%q, err=%v", draft, err)
	}
	t.Cleanup(resumed.Close)
	assertTranscriptImages(t, &resumed, prompt, 1)
	const followUp = "What was the color?"
	if resumed.Retry(t.Context(), cfg) || !resumed.Send(t.Context(), cfg, followUp) {
		t.Fatal("restored text follow-up admission")
	}
	settle(t, &resumed)
	assertTextMessage(t, messages, followUp)
	assertRequestImages(t, messages, prompt, green)
}

func TestImageTurnRefusesBusyOrQueuedWithoutChangingDraftState(t *testing.T) {
	part := pixelPart(t, color.NRGBA{G: 99, A: 255})
	finish := make(chan struct{})
	var messages [][]llm.Message
	cfg := imageLaunch(t, func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
		messages = append(messages, llm.CloneMessages(req.Messages))
		return func(yield func(llm.CompletionChunk, error) bool) {
			yield(llm.CompletionChunk{Content: "working"}, nil)
			select {
			case <-finish:
			case <-ctx.Done():
			}
		}
	})
	var thread session.Thread
	t.Cleanup(thread.Close)
	if !thread.Send(t.Context(), cfg, "first") {
		t.Fatal("text turn not admitted")
	}
	until(t, &thread, func() bool { return thread.Reply() != "" })
	const prompt = "new attachment"
	const queued = "queued text"
	if thread.SendWithAttachments(t.Context(), cfg, prompt, []llm.ContentPart{part}) || thread.Queue(queued) == 0 {
		t.Fatal("active turn admitted an attachment or refused text steering")
	}
	close(finish)
	settle(t, &thread)
	before := thread.Len()
	if len(thread.Queued()) != 1 || thread.SendWithAttachments(t.Context(), cfg, prompt, []llm.ContentPart{part}) || thread.Len() != before {
		t.Fatal("pending text queue did not exclude an image turn without a transcript append")
	}
	if !thread.Promote(t.Context(), cfg) {
		t.Fatal("queued text did not promote")
	}
	settle(t, &thread)
	if len(messages) != 2 {
		t.Fatalf("expected two text requests, got %d", len(messages))
	}
	assertTextMessage(t, messages[1], queued)
	assertTranscriptImages(t, &thread, prompt)
}

func TestImageTurnDoesNotDowngradeUnknownRoute(t *testing.T) {
	part := pixelPart(t, color.NRGBA{R: 13, A: 255})
	var messages []llm.Message
	cfg := setup(t, func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		messages = llm.CloneMessages(req.Messages)
		return func(yield func(llm.CompletionChunk, error) bool) { yield(llm.CompletionChunk{Content: "answer"}, nil) }
	})
	var thread session.Thread
	t.Cleanup(thread.Close)
	const prompt = "image on an unknown route"
	if !thread.SendWithAttachments(t.Context(), cfg, prompt, []llm.ContentPart{part}) {
		t.Fatal("unopened thread did not start target preparation")
	}
	settle(t, &thread)
	if len(messages) != 0 || thread.FailedPrompt() != prompt || !strings.Contains(thread.Status(), "does not support image input") || thread.Retry(t.Context(), cfg) {
		t.Fatalf("unsupported image turn did not fail closed: %s", thread.Status())
	}
	if !thread.Send(t.Context(), cfg, prompt) {
		t.Fatal("text-only turn not admitted on unknown route")
	}
	settle(t, &thread)
	assertTextMessage(t, messages, prompt)
	assertTranscriptImages(t, &thread, prompt, 1, 0)
}
