package zlog_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/zlog"
)

func TestSetupConfigRedirectsStdlibWhenEnabled(t *testing.T) {
	oldWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(oldWriter) })

	dir := t.TempDir()
	file, err := zlog.Setup(
		zlog.WithLogDir(dir),
		zlog.WithFilePrefix("test"),
		zlog.WithStdout(false),
		zlog.WithStdlib(true),
	)
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}

	log.Print("stdlib marker")
	if err := file.Close(); err != nil {
		t.Fatalf("close log file: %v", err)
	}

	matches, err := filepath.Glob(filepath.Join(dir, "test_*.log"))
	if err != nil {
		t.Fatalf("glob log file: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("log files = %v, want one", matches)
	}
	body, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(body), "stdlib marker") {
		t.Fatalf("log file body = %q, want stdlib marker", body)
	}
}

func TestSetupCreatesPrivateLogDirAndFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report POSIX permission bits")
	}
	dir := filepath.Join(t.TempDir(), "logs")
	file, err := zlog.Setup(zlog.WithLogDir(dir), zlog.WithStdout(false))
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })
	matches, err := filepath.Glob(filepath.Join(dir, "app_*.log"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("log files = %v, err = %v", matches, err)
	}
	for _, path := range []string{dir, matches[0]} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm() & 0o077; got != 0 {
			t.Errorf("%s permissions = %04o, group/other bits = %04o", path, info.Mode().Perm(), got)
		}
	}
}

type recordingFS struct {
	dirPerm  fs.FileMode
	filePerm fs.FileMode
}

func (r *recordingFS) MkdirAll(path string, perm fs.FileMode) error {
	r.dirPerm = perm
	return os.MkdirAll(path, perm)
}

func (r *recordingFS) OpenFile(path string, flag int, perm fs.FileMode) (io.ReadWriteCloser, error) {
	r.filePerm = perm
	return os.OpenFile(path, flag, perm)
}

func TestSetupPassesPrivatePermissionsToInjectedFS(t *testing.T) {
	fs := &recordingFS{}
	file, err := zlog.Setup(
		zlog.WithFS(fs),
		zlog.WithLogDir(filepath.Join(t.TempDir(), "logs")),
		zlog.WithStdout(false),
	)
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close log file: %v", err)
	}
	if fs.dirPerm != 0o700 || fs.filePerm != 0o600 {
		t.Fatalf("injected FS permissions: dir = %04o, file = %04o; want 0700/0600", fs.dirPerm, fs.filePerm)
	}
}

func TestDefaultConfigDoesNotRedirectStdlib(t *testing.T) {
	t.Parallel()

	cfg := zlog.DefaultConfig()
	if cfg.Stdlib {
		t.Fatal("DefaultConfig().Stdlib = true, want false")
	}
}

func TestDefaultFormats(t *testing.T) {
	t.Parallel()
	config := zlog.DefaultConfig()
	if config.FileFormat != zlog.FormatJSON() {
		t.Fatalf("FileFormat = %v, want JSON", config.FileFormat)
	}
	if config.StdoutFormat != zlog.FormatConsole() {
		t.Fatalf("StdoutFormat = %v, want console", config.StdoutFormat)
	}
}

func TestSetupFileFormats(t *testing.T) {
	formats := map[string]zlog.OutputFormat{
		"json":    zlog.FormatJSON(),
		"text":    zlog.FormatText(),
		"console": zlog.FormatConsole(),
	}
	for name, format := range formats {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file, err := zlog.Setup(
				zlog.WithLogDir(dir),
				zlog.WithFilePrefix(name),
				zlog.WithFileFormat(format),
				zlog.WithStdout(false),
				zlog.WithAddSource(false),
			)
			if err != nil {
				t.Fatalf("Setup: %v", err)
			}
			slog.Info("format marker", "answer", 42)
			if err := file.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			matches, err := filepath.Glob(filepath.Join(dir, name+"_*.log"))
			if err != nil || len(matches) != 1 {
				t.Fatalf("log files = %v, err = %v", matches, err)
			}
			body, err := os.ReadFile(matches[0])
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if bytes.Contains(body, []byte{0x1b}) {
				t.Fatalf("file contains ANSI escape: %q", body)
			}
			if !bytes.Contains(body, []byte("format marker")) || !bytes.Contains(body, []byte("answer")) {
				t.Fatalf("file omitted record data: %q", body)
			}
			if name == "json" {
				var record map[string]any
				if err := json.Unmarshal(bytes.TrimSpace(body), &record); err != nil {
					t.Fatalf("JSON output: %v: %q", err, body)
				}
			}
		})
	}
}

func TestSetupRejectsInvalidFormatBeforeOpeningFile(t *testing.T) {
	dir := t.TempDir()
	config := zlog.DefaultConfig()
	config.LogDir = dir
	config.FileFormat = zlog.OutputFormat(255)
	_, err := zlog.SetupConfig(config)
	if !errors.Is(err, zlog.ErrInvalidOutputFormat) {
		t.Fatalf("error = %v, want ErrInvalidOutputFormat", err)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatalf("ReadDir: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("created files for invalid config: %v", entries)
	}
}
