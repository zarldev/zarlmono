package whatsapp_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type pictures struct {
	url string
	err error
}

func (p pictures) GetProfilePictureInfo(context.Context, types.JID, *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	return &types.ProfilePictureInfo{URL: p.url}, p.err
}
func TestTrustedRedirectsAndBodyLimits(t *testing.T) {
	calls := 0
	client := whatsapp.MediaHTTPClient(transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://mmg-fna.whatsapp.net/media"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: -1, Body: io.NopCloser(bytes.NewReader([]byte("0123456789"))), Request: req}, nil
	}))
	req, _ := http.NewRequestWithContext(whatsapp.LimitMediaContext(t.Context(), 4), http.MethodGet, "https://mmg.whatsapp.net/media", nil)
	response, err := client.Do(req)
	if err != nil {
		t.Fatal("legitimate CDN redirect refused", err)
	}
	_, err = io.ReadAll(response.Body)
	response.Body.Close()
	if err == nil {
		t.Fatal("unbounded response accepted")
	}
	mapped := whatsapp.DownloadProblem(err, "Photo")
	var problem chat.MediaError
	if !errors.As(mapped, &problem) || problem.Code != "size" {
		t.Fatal("size failure lost", mapped)
	}
	for _, url := range []string{"http://pps.whatsapp.net/picture", "https://user:secret@pps.whatsapp.net/picture", "https://localhost/picture", "https://pps.whatsapp.net.evil.invalid/picture"} {
		request, _ := http.NewRequest(http.MethodGet, url, nil)
		if whatsapp.AllowedMediaURL(request) {
			t.Fatal("untrusted media accepted", url)
		}
	}
}
func TestAvatarPrivacyAndCDNBoundary(t *testing.T) {
	calls := 0
	client := whatsapp.MediaHTTPClient(transport(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("fixture bytes")), ContentLength: 13, Request: req}, nil
	}))
	jid := types.NewJID("12345", types.DefaultUserServer)
	_, err := whatsapp.FetchAvatar(t.Context(), pictures{err: whatsmeow.ErrProfilePictureUnauthorized}, client, jid, &whatsmeow.GetProfilePictureParams{Preview: true})
	var problem chat.MediaError
	if !errors.As(err, &problem) || problem.Code != "not-found" || calls != 0 {
		t.Fatal("private avatar admitted HTTP", err)
	}
	_, err = whatsapp.FetchAvatar(t.Context(), pictures{url: "https://evil.invalid/private?token=secret"}, client, jid, &whatsmeow.GetProfilePictureParams{})
	if err == nil || calls != 0 || strings.Contains(err.Error(), "secret") {
		t.Fatal("avatar URL boundary", err)
	}
	data, err := whatsapp.FetchAvatar(t.Context(), pictures{url: "https://pps.whatsapp.net/photo"}, client, jid, &whatsmeow.GetProfilePictureParams{Preview: true})
	if err != nil || string(data) != "fixture bytes" || calls != 1 {
		t.Fatal("authorized avatar failed", err)
	}
}
func TestDownloadFailuresAreSpecificAndSanitized(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{{whatsmeow.ErrMediaDownloadFailedWith404, "expired"}, {whatsmeow.ErrInvalidMediaHMAC, "integrity"}, {context.DeadlineExceeded, "timeout"}, {errors.New("secret URL https://x.invalid/token"), "network"}} {
		err := whatsapp.DownloadProblem(test.err, "Photo")
		var p chat.MediaError
		if !errors.As(err, &p) || p.Code != test.code || strings.Contains(p.Message, "token") || strings.Contains(p.Message, "over size") {
			t.Fatalf("wrong failure: %+v", err)
		}
	}
}
