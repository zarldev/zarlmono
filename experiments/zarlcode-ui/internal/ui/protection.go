package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/preferences"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/vault"
)

type protectionResult struct {
	mode  string
	count int
	err   error
}

// The window owns at most one migration. Join it before closing the state store.
type migration struct {
	result chan protectionResult
	cancel context.CancelFunc
}

func (m *migration) close() {
	if m.result != nil {
		m.cancel()
		<-m.result
		*m = migration{}
	}
}

func (c *chats) protectionRow(u *f.UI, field preferences.Field, mode string) f.Element {
	action, target := "enable encryption", prefs.CredentialProtectionPassphrase
	if mode == prefs.CredentialProtectionPassphrase {
		action, target = "disable encryption", prefs.CredentialProtectionOff
	}
	return f.FlexColumn(
		f.FlexRow(f.Text(field.Label).Color(ink).Weight(600).FontSize(14), space(), label("global", mauve)),
		label(field.Help, muted).WithTooltip(field.Help),
		f.FlexRow(label(mode, steel), space(), f.Button(action).ID("setting-"+field.Key).Small().Variant(f.Outline).OnClick(func() { c.confirmProtection(u, target) })).Align(f.AlignCenter), rule(),
	).Gap(5).Padding(3, 2)
}

func (c *chats) confirmProtection(u *f.UI, target string) {
	p := &c.settings
	if p.migration.result != nil {
		return
	}
	if p.editor.Dirty() != 0 {
		p.notice.Set("apply or discard pending settings first")
		return
	}
	if c.anyBusy() {
		p.notice.Set("wait for all active turns to finish first")
		return
	}
	store, dir := c.launch.Store, c.launch.VaultDir
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	change, err := preferences.PlanProtection(ctx, store, dir, target)
	if err != nil || change.From == target {
		p.notice.Set("check credential storage and reopen settings")
		return
	}
	warning, action := "Encrypt saved credentials for every workspace. You will need your vault passphrase to use them.", "encrypt credentials"
	if target == prefs.CredentialProtectionOff {
		warning = "This stores all saved and future credentials in plaintext in state.db, across every workspace. Anyone who can read that file can read the credentials."
		action = "store in plaintext"
	}
	// Mount fresh controls on every attempt. Removing the dialog also discards
	// password edit history; no secret is bound to the settings snapshot.
	password := func(id, title string) f.Element {
		input := f.Input().ID(id).AccessibleName(title).Placeholder(title).Fluid()
		input.Widget.Password = true
		return input
	}
	var children []f.Element
	if change.Unlock || change.Setup {
		title := "vault passphrase"
		if change.Setup {
			title = "new vault passphrase"
		}
		children = append(children, password("vault-pass", title))
	}
	if change.Setup {
		children = append(children, password("vault-repeat", "confirm new passphrase"))
	}
	message := f.NewProperty("")
	children = append(children, label("", salmon).BindText(message))
	remove := func() {
		u.Blur()
		if err := u.RemoveTree("vault-confirm"); err != nil {
			p.notice.Set("close credential settings and retry")
		}
	}
	confirm := func() {
		var pass, repeat string
		if change.Setup || change.Unlock {
			input, _ := u.Lookup("vault-pass")
			pass = input.Text
			if pass == "" {
				message.Set("enter your passphrase")
				return
			}
		}
		if change.Setup {
			input, _ := u.Lookup("vault-repeat")
			repeat = input.Text
			if repeat != pass {
				message.Set("passphrases do not match")
				return
			}
		}
		remove()
		p.notice.Set("updating credential protection…")
		job, stop := context.WithTimeout(context.Background(), 30*time.Second)
		result := make(chan protectionResult, 1)
		p.migration = migration{result: result, cancel: stop}
		go func() {
			defer stop()
			n, err := change.Migrate(job, store, dir, pass, repeat)
			result <- protectionResult{mode: target, count: n, err: err}
		}()
	}
	children = append(children, f.FlexRow(f.Button("cancel").ID("vault-cancel").Variant(f.Ghost).OnClick(remove), f.Button(action).ID("vault-apply").OnClick(confirm)))
	dialog := f.Dialog(children...).ID("vault-confirm").Title("credential protection  ·  all workspaces").Description(warning).BindOpen(f.NewProperty(true)).OnOpenChange(func(open bool) {
		if !open {
			u.Post(remove)
		}
	})
	if err := u.AddTree(dialog); err != nil {
		p.notice.Set("cannot open credential settings")
		return
	}
	u.Post(func() {
		if !u.FocusWidget("vault-pass") {
			u.FocusWidget("vault-cancel")
		}
	})
}

func (c *chats) pollProtection(u *f.UI) bool {
	p := &c.settings
	select {
	case result := <-p.migration.result:
		p.migration = migration{}
		switch {
		case errors.Is(result.err, vault.ErrWrongPassphrase):
			p.notice.Set("incorrect passphrase · no credentials changed")
		case result.err != nil:
			p.notice.Set("credential migration failed · check the vault and retry")
		default:
			p.editor.ProtectionChanged(result.mode)
			p.notice.Set(fmt.Sprintf("protection: %s  ·  %d credentials migrated", result.mode, result.count))
			c.drawSettings(u, false)
		}
		return true
	default:
		return false
	}
}
