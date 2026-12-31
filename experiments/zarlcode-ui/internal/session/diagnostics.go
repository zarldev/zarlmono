package session

import (
	"context"
	"errors"
	"io/fs"

	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
	"github.com/zarldev/zarlmono/zkit/vault"
)

var (
	errWorkspace = errors.New("open workspace")
	errSettings  = errors.New("load settings")
	errPrepare   = errors.New("prepare provider")
	errSandbox   = errors.New("start sandbox")
	errMCP       = errors.New("load MCP approvals")
)

// Use only fixed messages: the error chain may include private paths, command
// arguments, credential data or untrusted provider responses.
func failureHint(err error) string {
	switch {
	case errors.Is(err, errImageInput):
		return "selected model does not support image input · choose a vision model and retry"
	case errors.Is(err, errWorkspace):
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "workspace not found · reopen the project at its current path"
		case errors.Is(err, fs.ErrPermission):
			return "workspace access denied · check directory permissions"
		default:
			return "cannot open workspace · check the project directory"
		}
	case errors.Is(err, errSandbox):
		return "shell sandbox unavailable · check host sandbox support"
	case errors.Is(err, errMCP):
		return "cannot load MCP approvals · check settings → mcp servers"
	case errors.Is(err, prefs.ErrCredentialsLocked), errors.Is(err, prefs.ErrNoVault), errors.Is(err, vault.ErrLocked):
		return "credential vault locked · use the terminal client to unlock it"
	case errors.Is(err, prefs.ErrUnsupportedCredentialFormat):
		return "unsupported credential format · check provider sign-in"
	case errors.Is(err, errSettings):
		return "cannot load settings · run zarlcode doctor"
	case errors.Is(err, backends.ErrProviderDisabled):
		return "provider disabled · check settings → providers"
	case errors.Is(err, backends.ErrProviderNotFound):
		return "unknown provider · choose one in settings → providers"
	case errors.Is(err, backends.ErrKeyNotFound):
		return "provider key missing · check settings → providers"
	case errors.Is(err, backends.ErrInvalidProviderDef):
		return "invalid provider configuration · check settings → providers"
	case errors.Is(err, errPrepare):
		if errors.Is(err, context.DeadlineExceeded) {
			return "provider setup timed out · retry"
		}
		return "provider setup failed · check settings → models & routing"
	}
	return ""
}

// ResumeHint explains a failed restore without revealing stored session data.
func ResumeHint(err error) string {
	if hint := failureHint(err); hint != "" {
		return hint
	}
	if errors.Is(err, rewind.ErrTarget) {
		return "restore requires the original provider and model"
	}
	return "cannot restore here · open in the terminal client"
}
