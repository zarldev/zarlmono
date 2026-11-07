package testpolicy_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/tools/testpolicy"
)

func TestRunChecksCommittedZarlOSTestsAcrossNestedModules(t *testing.T) {
	for _, module := range []string{"zarlos", "zarlos/apps/zarlchat", "zarlos/apps/zarlplayer"} {
		t.Run(module, func(t *testing.T) {
			root := gitFixture(t)
			writeFile(t, root, module+"/go.mod", "module example.test/suite\n\ngo 1.27.0\n")
			path := module + "/widget/widget_test.go"
			writeFile(t, root, path, "package widget\n")
			commitAll(t, root)
			var diagnostics bytes.Buffer
			if err := testpolicy.Run(t.Context(), root, "HEAD", &diagnostics); !errors.Is(err, testpolicy.ErrViolations) {
				t.Fatalf("committed same-package test: %v; %s", err, &diagnostics)
			}
			if !strings.Contains(diagnostics.String(), path+": owned tests must use an external *_test package") {
				t.Fatalf("missing nested-module diagnostic: %s", &diagnostics)
			}

			writeFile(t, root, path, "package widget_test\n")
			commitAll(t, root)
			diagnostics.Reset()
			if err := testpolicy.Run(t.Context(), root, "HEAD", &diagnostics); err != nil {
				t.Fatalf("committed external test: %v; %s", err, &diagnostics)
			}
		})
	}
}
