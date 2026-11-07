package whatsapp

import (
	"context"
	"errors"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

const maxVideo = 64 << 20

const (
	problemOffline            = "offline"
	problemMetadata           = "metadata"
	problemSize               = "size"
	problemUnavailable        = "unavailable"
	problemRedirect           = "redirect"
	unavailableProfilePicture = "Profile picture is unavailable"
)

// DescribeMedia translates photo/video presentation without retaining protocol
// secrets. Privacy flags take precedence over thumbnails, captions and playback.
func DescribeMedia(msg *waE2E.Message, restricted bool) (chat.Message, bool) {
	photo, video := msg.GetImageMessage(), msg.GetVideoMessage()
	restricted = restricted || photo.GetViewOnce() || video.GetViewOnce() || photo.GetContextInfo().GetExpiration() > 0 || video.GetContextInfo().GetExpiration() > 0 || msg.GetExtendedTextMessage().GetContextInfo().GetExpiration() > 0
	if restricted {
		return chat.Message{Text: "[Disappearing / view-once message · open on your phone]", Kind: "private"}, true
	}
	if photo != nil {
		text := photo.GetCaption()
		if text == "" {
			text = "Photo"
		}
		return chat.Message{Text: text, Kind: "image", Image: true, Thumbnail: chat.PreviewBytes(photo.GetJPEGThumbnail())}, true
	}
	if video != nil {
		text := video.GetCaption()
		if text == "" {
			text = "Video"
		}
		return chat.Message{Text: text, Kind: "video", Video: true, Duration: video.GetSeconds(), Thumbnail: chat.PreviewBytes(video.GetJPEGThumbnail())}, true
	}
	return chat.Message{}, false
}
func (c *Client) storeAttachment(key string, msg *waE2E.Message) {
	var raw []byte
	video := false
	if img := msg.GetImageMessage(); img != nil {
		if len(img.GetDirectPath()) > 4096 || len(img.GetMediaKey()) != 32 || len(img.GetFileSHA256()) != 32 || len(img.GetFileEncSHA256()) != 32 {
			return
		}
		raw, _ = proto.Marshal(&waE2E.ImageMessage{DirectPath: proto.String(img.GetDirectPath()), MediaKey: img.GetMediaKey(), FileSHA256: img.GetFileSHA256(), FileEncSHA256: img.GetFileEncSHA256(), FileLength: proto.Uint64(img.GetFileLength())})
	} else if v := msg.GetVideoMessage(); v != nil {
		if len(v.GetDirectPath()) > 4096 || len(v.GetMediaKey()) != 32 || len(v.GetFileSHA256()) != 32 || len(v.GetFileEncSHA256()) != 32 {
			return
		}
		raw, _ = proto.Marshal(&waE2E.VideoMessage{DirectPath: proto.String(v.GetDirectPath()), MediaKey: v.GetMediaKey(), FileSHA256: v.GetFileSHA256(), FileEncSHA256: v.GetFileEncSHA256(), FileLength: proto.Uint64(v.GetFileLength()), Mimetype: proto.String(v.GetMimetype())})
		video = true
	} else {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, photoExists := c.media[key]
	_, videoExists := c.videos[key]
	if !photoExists && !videoExists {
		c.mediaOrder = append(c.mediaOrder, key)
	}
	if video {
		c.videos[key] = raw
	} else {
		c.media[key] = raw
	}
	for len(c.mediaOrder) > 256 {
		old := c.mediaOrder[0]
		delete(c.media, old)
		delete(c.videos, old)
		c.mediaOrder = c.mediaOrder[1:]
	}
}

// Video downloads the explicitly selected normal video into bounded memory.
// It neither starts a process nor opens a URL. View-once media is never indexed.
func (c *Client) downloadVideo(ctx context.Context, chatID, msgID string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.begin() {
		return nil, context.Canceled
	}
	defer c.wg.Done()
	select {
	case c.imageSlot <- struct{}{}:
		defer func() { <-c.imageSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
	if c.client == nil || !c.client.IsLoggedIn() {
		return nil, chat.MediaError{Code: problemOffline, Message: "WhatsApp is disconnected; cached videos remain available"}
	}
	raw, err := c.attachment(c.ctx, chatID, msgID, true)
	if err != nil {
		return nil, chat.MediaError{Code: problemMetadata, Message: "Video metadata is unavailable on this device"}
	}
	var video waE2E.VideoMessage
	if proto.Unmarshal(raw, &video) != nil {
		return nil, errors.New("invalid video metadata")
	}
	if video.GetFileLength() > maxVideo {
		return nil, chat.MediaError{Code: problemSize, Message: "Video exceeds the 64 MiB playback limit"}
	}
	data, err := c.client.Download(LimitMediaContext(ctx, maxVideo+32), &video)
	if err != nil {
		return nil, DownloadProblem(err, "Video")
	}
	return data, nil
}
