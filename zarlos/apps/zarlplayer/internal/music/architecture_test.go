package music_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Entity providers and persistence must remain behind the application Get
// boundary. UI authentication URL presentation may use net/url, but the UI may
// not issue HTTP, open SQL, or select native/Web API/LRCLIB provider adapters.
func TestUIRetrievalBoundary(t *testing.T) {
	root := filepath.Join("..", "ui")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			name, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if name == "net/http" || name == "database/sql" || strings.HasPrefix(name, "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library") || name == "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/app" || name == "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback" || name == "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets" || name == "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/lyricsprovider" {
				t.Errorf("%s imports %s: retrieval/wire/persistence policy belongs below music.Getter", path, name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
