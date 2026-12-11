package app_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestPackageOwnership(t *testing.T) {
	type rules struct {
		path   string
		banned []string
	}
	checks := []rules{
		{".", []string{}},
		{"../music/service", []string{"/internal/providers/", "/internal/playback", "/internal/libraryauth", "/internal/keyring", "/internal/lyricsprovider"}},
		{"../music", []string{"/internal/providers/", "/internal/playback", "/internal/libraryauth", "/internal/keyring", "/internal/app", "/internal/library", "/internal/assets", "net/http", "database/sql"}},
		{"../lyrics", []string{"/internal/", "net/http", "database/sql"}},
		{"../ui", []string{"/internal/app", "/internal/music/service", "/internal/providers/", "/internal/assets", "net/http", "database/sql"}},
	}
	for _, check := range checks {
		files, err := filepath.Glob(filepath.Join(check.path, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			node, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range node.Imports {
				name, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				for _, forbidden := range check.banned {
					if strings.Contains(name, forbidden) {
						t.Errorf("%s imports %s", file, name)
					}
				}
			}
			if check.path == "." {
				for _, decl := range node.Decls {
					if method, ok := decl.(*ast.FuncDecl); ok && method.Recv != nil {
						allowed := method.Name.Name == "Close" && len(method.Recv.List) == 1
						if allowed {
							star, ok := method.Recv.List[0].Type.(*ast.StarExpr)
							if !ok {
								allowed = false
							} else {
								ident, ok := star.X.(*ast.Ident)
								allowed = ok && ident.Name == "Runtime"
							}
						}
						if !allowed {
							t.Errorf("%s owns method %s; app must only wire", file, method.Name.Name)
						}
					}
					if method, ok := decl.(*ast.FuncDecl); ok && (method.Name.Name == "Get" || method.Name.Name == "PlayEntity") {
						t.Errorf("%s owns orchestration %s", file, method.Name.Name)
					}
				}
			}
		}
	}
}
