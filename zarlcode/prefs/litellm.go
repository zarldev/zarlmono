package prefs

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// ErrInvalidLiteLLMGateway distinguishes a malformed saved endpoint from a
// storage failure. Never include a rejected URL in diagnostics.
var ErrInvalidLiteLLMGateway = errors.New("invalid saved LiteLLM gateway")

// LiteLLMBaseURL returns the saved gateway root, or empty for the built-in default.
func (s *Service) LiteLLMBaseURL(ctx context.Context) (string, error) {
	value, err := s.GetSetting(ctx, ScopeEffective, KeyLiteLLMBaseURL)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	root, err := gatewayRoot(value.Value)
	if err != nil {
		return "", ErrInvalidLiteLLMGateway
	}
	return root, nil
}

// SetLiteLLMBaseURL saves a workspace gateway root. Blank clears the override.
func (s *Service) SetLiteLLMBaseURL(ctx context.Context, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return s.DeleteSetting(ctx, ScopeWorkspace, KeyLiteLLMBaseURL)
	}
	root, err := gatewayRoot(raw)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, ScopeWorkspace, KeyLiteLLMBaseURL, root)
}

// The native adapter appends protocol-specific paths. Never persist credentials
// in a plaintext setting or include rejected URLs in diagnostics.
func gatewayRoot(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || strings.ContainsAny(raw, "?#\\ ") || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("use an HTTP(S) gateway root without credentials, query or fragment")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", errors.New("invalid gateway port")
		}
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if strings.Contains(path, "/v1/") {
		return "", errors.New("use the gateway root, not a /v1/ API path")
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(strings.TrimSuffix(path, "/v1"), "/"), nil
}
