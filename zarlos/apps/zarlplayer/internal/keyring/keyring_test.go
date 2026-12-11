package keyring_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
)

const secretPrefix = "zarlplayer:v1:"

type call struct {
	args     []string
	stdin    string
	capture  bool
	deadline time.Duration
}

type fakeRunner struct {
	calls  []call
	out    []byte
	err    error
	block  bool
	stored string
}

func (f *fakeRunner) Run(ctx context.Context, args []string, stdin string, capture bool) ([]byte, error) {
	left := time.Duration(0)
	if end, ok := ctx.Deadline(); ok {
		left = time.Until(end)
	}
	f.calls = append(f.calls, call{append([]string(nil), args...), stdin, capture, left})
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if !capture && f.err == nil {
		f.stored = stdin
	}
	return f.out, f.err
}

func TestDesktopArgumentsAndProfileCanonicalization(t *testing.T) {
	f := &fakeRunner{out: []byte(secretPrefix + base64.StdEncoding.EncodeToString([]byte("  leading and trailing  ")) + "\n")}
	d := keyring.NewDesktop(f)
	profile := filepath.Join(t.TempDir(), "sub", "..", "session")
	secret, err := d.Lookup(t.Context(), profile)
	if err != nil || secret != "  leading and trailing  " {
		t.Fatalf("Lookup = %q, %v", secret, err)
	}
	if err := d.Store(t.Context(), filepath.Clean(profile), "  unlock\n\n"); err != nil {
		t.Fatal(err)
	}
	absolute, err := filepath.Abs(profile)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(absolute))
	attrs := []string{"application", "zarlplayer", "profile", hex.EncodeToString(sum[:])}
	if want := append([]string{"lookup"}, attrs...); !reflect.DeepEqual(f.calls[0].args, want) {
		t.Fatalf("lookup args = %q, want %q", f.calls[0].args, want)
	}
	if want := append([]string{"store", "--label=zarlplayer session unlock"}, attrs...); !reflect.DeepEqual(f.calls[1].args, want) {
		t.Fatalf("store args = %q, want %q", f.calls[1].args, want)
	}
	if f.calls[0].stdin != "" || !f.calls[0].capture || f.calls[1].stdin != secretPrefix+base64.StdEncoding.EncodeToString([]byte("  unlock\n\n")) || f.calls[1].capture {
		t.Fatalf("incorrect stdin/capture settings: %+v", f.calls)
	}
	if strings.Contains(strings.Join(f.calls[1].args, " "), "unlock\n") {
		t.Fatal("secret passed as argument")
	}
	for i, limit := range []time.Duration{2 * time.Second, 2 * time.Second} {
		if f.calls[i].deadline <= 0 || f.calls[i].deadline > limit {
			t.Fatalf("command %d deadline remaining = %s", i, f.calls[i].deadline)
		}
	}
	if f.calls[0].deadline > 3*time.Second {
		t.Fatal("startup lookup is too slow")
	}
	if _, err := d.Lookup(t.Context(), profile+"2"); err != nil {
		t.Fatal(err)
	}
	if f.calls[2].args[4] == f.calls[0].args[4] {
		t.Fatal("different profiles share an item")
	}
}

func TestEncodedRoundTrip(t *testing.T) {
	for _, secret := range []string{" x ", "雪🔒", "x\n\n", "\n", "a\r\nb\n"} {
		f := &fakeRunner{}
		d := keyring.NewDesktop(f)
		if err := d.Store(t.Context(), "profile", secret); err != nil {
			t.Fatal(err)
		}
		if f.stored == secret || !strings.HasPrefix(f.stored, secretPrefix) {
			t.Fatalf("secret not encoded on stdin: %q", secret)
		}
		for _, arg := range f.calls[0].args {
			if arg == secret || arg == f.stored {
				t.Fatal("secret passed as CLI argument")
			}
		}
		f.out = []byte(f.stored + "\n")
		got, err := d.Lookup(t.Context(), "profile")
		if err != nil || got != secret {
			t.Fatalf("round trip %q = %q, %v", secret, got, err)
		}
	}
}

func TestInvalidLookupFormats(t *testing.T) {
	for _, output := range []string{"raw legacy\n", "zarlplayer:v2:eA==\n", secretPrefix + "%%%\n", secretPrefix + "\n", secretPrefix + "AA==\n", secretPrefix + "eA==\n\n"} {
		f := &fakeRunner{out: []byte(output)}
		if _, err := keyring.NewDesktop(f).Lookup(t.Context(), "profile"); !errors.Is(err, keyring.ErrSecret) || err.Error() != keyring.ErrSecret.Error() {
			t.Fatalf("Lookup(%q) = %v; want sanitized ErrSecret", output, err)
		}
	}
}

func TestMissingInvalidAndSanitizedErrors(t *testing.T) {
	f := &fakeRunner{}
	d := keyring.NewDesktop(f)
	if _, err := d.Lookup(t.Context(), "profile"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("missing item = %v", err)
	}
	for _, profile := range []string{"", "bad\x00path"} {
		if _, err := d.Lookup(t.Context(), profile); !errors.Is(err, keyring.ErrProfile) {
			t.Fatalf("invalid profile = %v", err)
		}
	}
	for _, secret := range []string{"", "bad\x00secret"} {
		if err := d.Store(t.Context(), "profile", secret); !errors.Is(err, keyring.ErrSecret) {
			t.Fatalf("invalid secret = %v", err)
		}
	}
	if len(f.calls) != 1 {
		t.Fatalf("invalid input reached subprocess: %d calls", len(f.calls))
	}
	f.err = errors.New("sensitive stderr or secret")
	for _, err := range []error{func() error { _, err := d.Lookup(t.Context(), "profile"); return err }(), d.Store(t.Context(), "profile", "secret")} {
		if !errors.Is(err, keyring.ErrUnavailable) || strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsanitized error: %v", err)
		}
	}
}

func TestCancelledCommand(t *testing.T) {
	f := &fakeRunner{block: true}
	d := keyring.NewDesktop(f)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Lookup(ctx, "profile"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lookup = %v", err)
	}
	if err := d.Store(ctx, "profile", "secret"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled store = %v", err)
	}
}

func TestExitStatusAndTimeouts(t *testing.T) {
	// Construct a real typed ExitError without ever invoking secret-tool.
	exitOne := exec.Command("sh", "-c", "exit 1").Run()
	var typed *exec.ExitError
	if !errors.As(exitOne, &typed) {
		t.Fatalf("expected typed exit error: %v", exitOne)
	}
	f := &fakeRunner{err: exitOne}
	d := keyring.NewDesktop(f)
	if _, err := d.Lookup(t.Context(), "profile"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("exit 1 lookup = %v", err)
	}
	f.out = []byte("unexpected")
	if _, err := d.Lookup(t.Context(), "profile"); !errors.Is(err, keyring.ErrUnavailable) {
		t.Fatalf("exit 1 with stdout = %v", err)
	}
	if err := d.Store(t.Context(), "profile", "secret"); !errors.Is(err, keyring.ErrUnavailable) {
		t.Fatalf("exit 1 store = %v", err)
	}
	f = &fakeRunner{block: true}
	d = keyring.NewDesktop(f)
	if _, err := d.Lookup(t.Context(), "profile"); !errors.Is(err, keyring.ErrUnavailable) {
		t.Fatalf("own lookup timeout = %v", err)
	}
	if err := d.Store(t.Context(), "profile", "secret"); !errors.Is(err, keyring.ErrUnavailable) {
		t.Fatalf("own store timeout = %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if _, err := d.Lookup(ctx, "profile"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller lookup deadline = %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel2()
	if err := d.Store(ctx2, "profile", "secret"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller store deadline = %v", err)
	}
}
