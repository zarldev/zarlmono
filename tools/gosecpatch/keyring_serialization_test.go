package gosecpatch_test

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/securego/gosec/v2"
	"github.com/securego/gosec/v2/rules"
)

func TestG117ConfidentialKeyringDataflow(t *testing.T) {
	t.Setenv("GOWORK", "off")
	const module = "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer"
	for _, tc := range []struct {
		name, extra string
		want        int
	}{
		{"secure only", `return store.Store(ctx, "profile", string(value))`, 0},
		{"marshal indent secure only", `return store.Store(ctx, "profile", string(value))`, 0},
		{"mixed file sink", `_, _ = os.Stdout.Write(value); return store.Store(ctx, "profile", string(value))`, 1},
		{"mixed write file", `_ = os.WriteFile("secret.json", value, 0600); return store.Store(ctx, "profile", string(value))`, 1},
		{"mixed log", `log.Print(value); return store.Store(ctx, "profile", string(value))`, 1},
		{"mixed network", `_, _ = http.Post("http://example.invalid", "application/json", bytes.NewReader(value)); return store.Store(ctx, "profile", string(value))`, 1},
		{"alias", `alias := value; _ = alias; return store.Store(ctx, "profile", string(value))`, 1},
		{"return escape", `return fmt.Errorf("%s", value)`, 1},
		{"unknown call", `fmt.Print(value); return store.Store(ctx, "profile", string(value))`, 1},
		{"nested function", `f := func() error { return store.Store(ctx, "profile", string(value)) }; return f()`, 1},
		{"shadowed method", `return fake{}.Store(ctx, "profile", string(value))`, 1},
		{"reassignment", `value = nil; return store.Store(ctx, "profile", string(value))`, 1},
		{"unsafe json", `_ = value; return nil`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(path, text string) {
				t.Helper()
				file := filepath.Join(root, path)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write("go.mod", "module "+module+"\n\ngo 1.27.0\n")
			write("internal/keyring/keyring.go", `package keyring
import "context"
type Backend interface { Store(context.Context, string, string) error }
`)
			marshal := "json.Marshal"
			if tc.name == "marshal indent secure only" {
				marshal = "json.MarshalIndent"
			}
			args := "Config{Password: \"secret\"}"
			if marshal == "json.MarshalIndent" {
				args += `, "", "  "`
			}
			write("playback/playback.go", fmt.Sprintf(`package playback
import (
 "context"
 "encoding/json"
 "bytes"
 "log"
 "net/http"
 "fmt"
 "os"
 "%s/internal/keyring"
)
type Config struct { Password string }
type fake struct{}
func (fake) Store(context.Context, string, string) error { return nil }
func Save(ctx context.Context, store keyring.Backend) error {
 value, err := %s(%s)
 if err != nil { return err }
 %s
}
var _ = fmt.Print
var _ = bytes.NewReader
var _ = log.Print
var _ = http.Post
var _ = os.Stdout
`, module, marshal, args, tc.extra))
			logger := slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
			analyzer := gosec.NewAnalyzer(gosec.NewConfig(), false, false, false, 1, logger)
			analyzer.LoadRules(rules.Generate(false, rules.NewRuleFilter(false, "G117")).RulesInfo())
			if err := analyzer.Process(nil, filepath.Join(root, "playback")); err != nil {
				t.Fatal(err)
			}
			issues, _, _ := analyzer.Report()
			if len(issues) != tc.want {
				t.Fatalf("G117 issues = %d, want %d: %v", len(issues), tc.want, issues)
			}
		})
	}
}
