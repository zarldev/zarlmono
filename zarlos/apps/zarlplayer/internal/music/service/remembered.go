package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// EnableDesktopKeyring opts this service into desktop-backed session unlocks.
// The default is disabled, including for tests and demo mode.
func (s *Service) EnableDesktopKeyring(backend music.SecretStore) {
	s.commands.Lock()
	defer s.commands.Unlock()
	s.mu.Lock()
	s.keyring = backend
	s.mu.Unlock()
}

// SessionStatus reports a non-sensitive warning after a working connection.
func (s *Service) SessionStatus() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionStatus
}

// PasswordlessSession reports whether the native engine owns session persistence.
func (s *Service) PasswordlessSession() bool {
	s.mu.Lock()
	engine := s.engine
	s.mu.Unlock()
	capability, ok := engine.(interface{ PasswordlessSession() bool })
	return ok && capability.PasswordlessSession()
}

// Restore unlocks only an existing encrypted session; it never initiates pairing.
// A missing or locked keyring leaves the manual L path available.
func (s *Service) Restore(ctx context.Context) error {
	s.commands.Lock()
	defer s.commands.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer func() { stop(); cancel() }()
	if err := s.commandContextErr(ctx); err != nil {
		return err
	}
	if state := s.engine.Snapshot(); state.Ready && state.Account != "" {
		return nil
	}
	if s.PasswordlessSession() {
		s.mu.Lock()
		account := s.account
		s.mu.Unlock()
		if account == "" {
			return nil
		}
		var restoreErr error
		if restorer, ok := s.engine.(interface {
			RestoreAutomaticForAccount(context.Context, string) error
		}); ok {
			restoreErr = restorer.RestoreAutomaticForAccount(ctx, account)
		} else if restorer, ok := s.engine.(interface{ RestoreAutomatic(context.Context) error }); ok {
			restoreErr = restorer.RestoreAutomatic(ctx)
		} else {
			return s.passwordlessRestoreWarning()
		}
		if restoreErr != nil {
			if err := s.commandContextErr(ctx); err != nil {
				return err
			}
			return s.passwordlessRestoreWarning()
		}
		if err := s.commandContextErr(ctx); err != nil {
			return err
		}
		state := s.engine.Snapshot()
		if state.Ready && state.Account != account {
			return s.passwordlessRestoreWarning()
		}
		if !state.Ready || state.Account == "" {
			return nil
		}
		if err := s.finishConnection(); err != nil {
			if err := s.commandContextErr(ctx); err != nil {
				return err
			}
			return s.passwordlessRestoreWarning()
		}
		s.mu.Lock()
		s.sessionStatus = ""
		s.mu.Unlock()
		return nil
	}
	info, err := os.Stat(filepath.Join(s.dir, "credentials", "session.enc"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("could not check saved session; use m → Connect playback")
	}
	s.mu.Lock()
	backend := s.keyring
	s.mu.Unlock()
	if backend == nil {
		return nil
	}
	pass, err := backend.Lookup(ctx, s.dir)
	if err != nil {
		if err := s.commandContextErr(ctx); err != nil {
			return err
		}
		if errors.Is(err, music.ErrSecretNotFound) || errors.Is(err, music.ErrSecretUnavailable) {
			return nil
		}
		return errors.New("could not access saved session unlock; use m → Connect playback")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if pass == "" {
		return errors.New("saved session unlock is empty; use m → Connect playback")
	}
	restorer, ok := s.engine.(interface {
		Restore(context.Context, string) error
	})
	if !ok {
		return errors.New("session restore is unavailable; use m → Connect playback")
	}
	if err := restorer.Restore(ctx, pass); err != nil {
		if err := s.commandContextErr(ctx); err != nil {
			return err
		}
		return errors.New("could not unlock saved session; use m → Connect playback")
	}
	if err := s.commandContextErr(ctx); err != nil {
		return err
	}
	if err := s.finishConnection(); err != nil {
		if err := s.commandContextErr(ctx); err != nil {
			return err
		}
		return errors.New("could not finish saved session; use m → Connect playback")
	}
	s.mu.Lock()
	s.sessionStatus = ""
	s.mu.Unlock()
	return nil
}

func (s *Service) passwordlessRestoreWarning() error {
	const warning = "stored playback session could not be restored; unlock the desktop keyring or connect once"
	s.mu.Lock()
	s.sessionStatus = warning
	s.mu.Unlock()
	return errors.New(warning)
}
