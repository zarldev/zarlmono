package whatsapp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

type mediaFetcher struct{ client *Client }

func (f mediaFetcher) Fetch(ctx context.Context, ref chat.MediaRef) (chat.RawMedia, error) {
	c := f.client
	switch ref.Kind {
	case chat.Photo:
		data, err := c.downloadPhoto(ctx, ref.ChatID, ref.MessageID)
		return chat.RawMedia{Kind: ref.Kind, Data: data}, err
	case chat.Video:
		data, err := c.downloadVideo(ctx, ref.ChatID, ref.MessageID)
		return chat.RawMedia{Kind: ref.Kind, Data: data}, err
	case chat.Poster:
		for _, m := range c.Messages(ref.ChatID) {
			if m.ID == ref.MessageID && m.Video && len(m.Thumbnail) > 0 {
				return chat.RawMedia{Kind: ref.Kind, Data: []byte(m.Thumbnail)}, nil
			}
		}
		return chat.RawMedia{}, chat.MediaError{Code: problemUnavailable, Message: "Video preview is unavailable", RetryAt: time.Now().Add(5 * time.Minute)}
	case chat.Avatar:
		data, err := c.downloadAvatar(ctx, ref)
		return chat.RawMedia{Kind: ref.Kind, Data: data}, err
	default:
		return chat.RawMedia{}, chat.MediaError{Code: "reference", Message: "Unsupported media reference"}
	}
}

// Get is the UI's single media boundary: account/ref validation and privacy fence
// followed by the prepared memory/local/provider asset store. It never fabricates
// successful media on a provider failure, and usable local assets win first.
func (c *Client) Get(ctx context.Context, ref chat.MediaRef, query chat.MediaQuery) (chat.MediaResult, error) {
	if err := ctx.Err(); err != nil {
		return chat.MediaResult{}, err
	}
	if !c.begin() {
		return chat.MediaResult{}, context.Canceled
	}
	defer c.wg.Done()
	c.mu.Lock()
	store, account := c.assets, c.account
	c.mu.Unlock()
	if store == nil || account == "" {
		return chat.MediaResult{State: chat.MediaState{Status: problemUnavailable, Problem: chat.MediaError{Code: problemOffline, Message: "No linked media session is available"}}}, nil
	}
	switch ref.Kind {
	case chat.Photo, chat.Video, chat.Poster, chat.Avatar:
	default:
		return chat.MediaResult{}, errors.New("invalid media kind")
	}
	if ref.Kind == chat.Avatar {
		if ref.PersonID == "self" {
			ref.PersonID = "whatsapp:" + account
		}
		jid, err := types.ParseJID(strings.TrimPrefix(ref.PersonID, "whatsapp:"))
		if err != nil || (jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer && jid.Server != types.GroupServer) {
			return chat.MediaResult{}, errors.New("invalid avatar identity")
		}
		ref.PersonID = c.chatKey(jid)
	} else {
		if !strings.HasPrefix(ref.ChatID, "whatsapp:") || ref.MessageID == "" || len(ref.MessageID) > 256 {
			return chat.MediaResult{}, errors.New("invalid attachment identity")
		}
		revoked, err := c.archive.Revoked(c.ctx, account, ref.ChatID, ref.MessageID)
		if err != nil {
			if c.ctx.Err() != nil {
				return chat.MediaResult{}, c.ctx.Err()
			}
			return chat.MediaResult{State: chat.MediaState{Status: "unavailable", Problem: chat.MediaError{Code: "storage", Message: "Attachment metadata could not be read from the profile"}}}, nil
		}
		if revoked {
			return chat.MediaResult{State: chat.MediaState{Status: "unavailable", Problem: chat.MediaError{Code: "removed", Message: "This attachment is no longer retained"}}}, nil
		}
	}
	return store.Get(ctx, account, ref, query)
}
func (c *Client) downloadAvatar(ctx context.Context, ref chat.MediaRef) ([]byte, error) {
	if !c.begin() {
		return nil, context.Canceled
	}
	defer c.wg.Done()
	if !c.client.IsLoggedIn() {
		return nil, chat.MediaError{Code: "offline", Message: "WhatsApp is disconnected"}
	}
	jid, err := types.ParseJID(strings.TrimPrefix(ref.PersonID, "whatsapp:"))
	if err != nil {
		return nil, errors.New("invalid avatar identity")
	}
	params := &whatsmeow.GetProfilePictureParams{Preview: true}
	c.mu.Lock()
	params.IsCommunity = c.communities[ref.PersonID]
	c.mu.Unlock()
	if common, err := types.ParseJID(strings.TrimPrefix(ref.ChatID, "whatsapp:")); err == nil && common.Server == types.GroupServer {
		params.CommonGID = common
	}
	return FetchAvatar(ctx, c.client, c.mediaHTTP, jid, params)
}

// ProfilePictureGetter is the authorized provider port used by avatar retrieval.
type ProfilePictureGetter interface {
	GetProfilePictureInfo(context.Context, types.JID, *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error)
}

// FetchAvatar fetches only provider-authorized, bounded HTTPS CDN picture bytes.
// Missing/private pictures return a quiet typed negative result, not a raw URL.
func FetchAvatar(ctx context.Context, pictures ProfilePictureGetter, client *http.Client, jid types.JID, params *whatsmeow.GetProfilePictureParams) ([]byte, error) {
	info, err := pictures.GetProfilePictureInfo(ctx, jid, params)
	if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) {
		return nil, chat.MediaError{Code: "not-found", Message: unavailableProfilePicture, RetryAt: time.Now().Add(5 * time.Minute)}
	}
	if err != nil {
		return nil, DownloadProblem(err, "Profile picture")
	}
	if info == nil || info.URL == "" {
		return nil, chat.MediaError{Code: "not-found", Message: unavailableProfilePicture, RetryAt: time.Now().Add(5 * time.Minute)}
	}
	// URL is provider-supplied but is still checked before any HTTP admission.
	parsed, err := url.Parse(info.URL)
	if err != nil {
		return nil, chat.MediaError{Code: problemRedirect, Message: "Untrusted profile picture location"}
	}
	request, err := http.NewRequestWithContext(LimitMediaContext(ctx, 2<<20), http.MethodGet, parsed.String(), nil)
	if err != nil || !AllowedMediaURL(request) {
		return nil, chat.MediaError{Code: problemRedirect, Message: "Untrusted profile picture location"}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, DownloadProblem(err, "Profile picture")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusNotFound {
			return nil, chat.MediaError{Code: "denied", Message: unavailableProfilePicture, HTTPStatus: response.StatusCode, RetryAt: time.Now().Add(5 * time.Minute)}
		}
		return nil, DownloadProblem(whatsmeow.DownloadHTTPError{Response: response}, "Profile picture")
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, DownloadProblem(err, "Profile picture")
	}
	return data, nil
}
