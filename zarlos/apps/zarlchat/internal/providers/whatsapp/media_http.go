package whatsapp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

var errMediaSize = errors.New("media transfer byte limit")

type mediaLimitKey struct{}

// LimitMediaContext applies a per-request encrypted-transfer ceiling. The SDK
// receives the same context and retains its normal integrity/decryption checks.
func LimitMediaContext(ctx context.Context, limit int64) context.Context {
	return context.WithValue(ctx, mediaLimitKey{}, limit)
}

type boundedTransport struct{ base http.RoundTripper }

func (t boundedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	limit, ok := req.Context().Value(mediaLimitKey{}).(int64)
	if !ok {
		limit = (32 << 20) + 32
	}
	if resp.ContentLength > limit {
		if closeErr := resp.Body.Close(); closeErr != nil {
			return nil, errors.Join(errMediaSize, closeErr)
		}
		return nil, errMediaSize
	}
	resp.Body = &boundedBody{ReadCloser: resp.Body, left: limit}
	return resp, nil
}

type boundedBody struct {
	io.ReadCloser
	left int64
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.ReadCloser.Read(p)
	if int64(n) > b.left {
		n = int(b.left)
		b.left = 0
		return n, errMediaSize
	}
	b.left -= int64(n)
	return n, err
}

// MediaHTTPClient permits only bounded WhatsApp CDN redirects, unlike the old
// blanket redirect rejection. It owns no transport; the caller closes base.
func MediaHTTPClient(base http.RoundTripper) *http.Client {
	return &http.Client{Transport: boundedTransport{base}, Timeout: 90 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !AllowedMediaURL(req) {
			return chat.MediaError{Code: problemRedirect, Message: "WhatsApp media redirected outside its trusted CDN"}
		}
		return nil
	}}
}

// AllowedMediaURL rejects plaintext, credentials, arbitrary ports and non-CDN
// hosts without exposing signed media URLs in logs or error text.
func AllowedMediaURL(req *http.Request) bool {
	u := req.URL
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	for _, suffix := range []string{"whatsapp.net", "fbcdn.net", "fbsbx.com"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

// DownloadProblem translates SDK failures once, preserving the real failure
// category while never displaying signed URLs, media keys or raw network errors.
func DownloadProblem(err error, kind string) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	var typed chat.MediaError
	if errors.As(err, &typed) {
		return typed
	}
	if errors.Is(err, errMediaSize) {
		return chat.MediaError{Code: problemSize, Message: kind + " exceeds its download byte limit"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return chat.MediaError{Code: "timeout", Message: kind + " download timed out"}
	}
	var status whatsmeow.DownloadHTTPError
	if errors.As(err, &status) && status.Response != nil {
		code := status.StatusCode
		p := chat.MediaError{Code: "http", HTTPStatus: code, Message: kind + " download was refused by WhatsApp"}
		switch code {
		case 403:
			p.Code = "denied"
			p.Message = kind + " access was denied by WhatsApp (HTTP 403)"
		case 404, 410:
			p.Code = "expired"
			p.Message = kind + " is no longer available from WhatsApp; no local copy exists"
		case 429:
			p.Code = "rate-limit"
			p.Message = "WhatsApp media requests are rate limited"
			p.RetryAt = time.Now().Add(5 * time.Minute)
		}
		return p
	}
	for _, identity := range []error{whatsmeow.ErrInvalidMediaHMAC, whatsmeow.ErrInvalidMediaEncSHA256, whatsmeow.ErrInvalidMediaSHA256, whatsmeow.ErrInvalidUnencryptedMediaSHA256, whatsmeow.ErrTooShortFile} {
		if errors.Is(err, identity) {
			return chat.MediaError{Code: "integrity", Message: kind + " failed WhatsApp integrity verification"}
		}
	}
	if errors.Is(err, whatsmeow.ErrNoURLPresent) {
		return chat.MediaError{Code: problemMetadata, Message: kind + " has no downloadable media reference"}
	}
	return chat.MediaError{Code: "network", Message: kind + " download connection failed"}
}
