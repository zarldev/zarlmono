package whatsapp_test

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

func TestPhotoAndVideoThumbnailsRespectPrivacy(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 300, 180))); err != nil {
		t.Fatal(err)
	}
	video := &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Caption: proto.String("A lovely evening"), Seconds: proto.Uint32(17), JPEGThumbnail: b.Bytes()}}
	photo := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("Photo caption"), JPEGThumbnail: b.Bytes()}}
	for _, raw := range []*waE2E.Message{photo, video} {
		msg, ok := whatsapp.DescribeMedia(raw, false)
		if !ok || msg.Thumbnail == "" || msg.Text == "" {
			t.Fatal("media metadata missing")
		}
		msg, ok = whatsapp.DescribeMedia(raw, true)
		if !ok || msg.Image || msg.Video || msg.Thumbnail != "" || msg.Kind != "private" {
			t.Fatal("private media exposed")
		}
	}
	msg, _ := whatsapp.DescribeMedia(video, false)
	if !msg.Video || msg.Duration != 17 || msg.Image {
		t.Fatal("video classification")
	}
	video.VideoMessage.ViewOnce = proto.Bool(true)
	msg, _ = whatsapp.DescribeMedia(video, false)
	if msg.Thumbnail != "" || msg.Video {
		t.Fatal("direct view-once exposed")
	}
	photo.ImageMessage.ContextInfo = &waE2E.ContextInfo{Expiration: proto.Uint32(86400)}
	msg, _ = whatsapp.DescribeMedia(photo, false)
	if msg.Thumbnail != "" || msg.Image {
		t.Fatal("ephemeral thumbnail exposed")
	}
}
