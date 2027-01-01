package preferences

import (
	"context"
	"errors"
	"fmt"

	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/vault"
)

// ProtectionChange describes one explicitly confirmed, database-wide migration.
// It never contains a password. Recheck the original state before writing.
type ProtectionChange struct {
	From, To      string
	Unlock, Setup bool
}

// PlanProtection returns the prompt requirements without opening a vault.
func PlanProtection(ctx context.Context, store *db.Store, dir, to string) (ProtectionChange, error) {
	if dir == "" || (to != prefs.CredentialProtectionOff && to != prefs.CredentialProtectionPassphrase) {
		return ProtectionChange{}, errors.New("invalid credential protection request")
	}
	svc := prefs.NewService(store, nil, "")
	from, err := svc.CredentialProtection(ctx)
	if err != nil {
		return ProtectionChange{}, fmt.Errorf("read protection mode: %w", err)
	}
	exists, err := vault.Exists(dir)
	if err != nil {
		return ProtectionChange{}, fmt.Errorf("check vault: %w", err)
	}
	if !exists {
		encrypted, err := svc.HasVaultBackedKeys(ctx)
		if err != nil {
			return ProtectionChange{}, fmt.Errorf("check credential storage: %w", err)
		}
		if encrypted {
			return ProtectionChange{}, vault.ErrUninitialised
		}
	}
	return ProtectionChange{From: from, To: to, Unlock: exists, Setup: !exists && to == prefs.CredentialProtectionPassphrase}, nil
}

// Migrate runs only the credential service's transactional transitions. A
// wrong passphrase returns to the UI rather than retrying the same input.
func (change ProtectionChange) Migrate(ctx context.Context, store *db.Store, dir, pass, repeat string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	current, err := PlanProtection(ctx, store, dir, change.To)
	if err != nil {
		return 0, err
	}
	if current != change {
		return 0, errors.New("credential protection changed; reopen settings")
	}
	var v *vault.Vault
	if change.Unlock || change.Setup {
		if pass == "" || (change.Setup && pass != repeat) {
			return 0, vault.ErrWrongPassphrase
		}
		v, err = vault.Open(dir, func(setup, retry bool) (string, error) {
			if retry || setup != change.Setup {
				return "", vault.ErrWrongPassphrase
			}
			return pass, nil
		})
		if err != nil {
			return 0, fmt.Errorf("unlock credential storage: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	svc := prefs.NewService(store, v, "")
	if change.To == prefs.CredentialProtectionOff {
		return svc.DisableCredentialProtection(ctx)
	}
	return svc.EnableCredentialProtection(ctx)
}
