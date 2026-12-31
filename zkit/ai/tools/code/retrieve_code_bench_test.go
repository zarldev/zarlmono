package code_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// BenchmarkRetrieveCodeWorkspace includes the authorised walk, reads, parsing,
// scoring and rendering. Run with -benchtime=40x for comparable percentiles.
func BenchmarkRetrieveCodeWorkspace(b *testing.B) {
	root := b.TempDir()
	for i := range 120 {
		writeRetrievalSource(b, root, i, 0)
	}
	for _, workload := range []struct {
		name, query string
	}{
		{"identifier", "Load73_9"},
		{"assignment", "locate the workspace loader for a session and explain how configuration errors are handled before returning the result"},
	} {
		for _, phase := range []string{"cold", "warm", "update"} {
			b.Run(workload.name+"/"+phase, func(b *testing.B) {
				benchmarkRetrieval(b, root, phase, workload.query)
			})
		}
	}
}

func writeRetrievalSource(b *testing.B, root string, i, version int) {
	b.Helper()
	name := filepath.Join(root, fmt.Sprintf("loader_%03d.go", i))
	var body strings.Builder
	body.WriteString("package loader\n")
	for j := range 18 {
		fmt.Fprintf(&body, `func Load%d_%d(session string) string {
	// Workspace configuration
	if session == "" { return "missing" }
	return session + "%d"
}
`, i, j, version)
	}
	if err := os.WriteFile(name, []byte(body.String()), 0o600); err != nil {
		b.Fatal(err)
	}
}

func benchmarkRetrieval(b *testing.B, root, phase, query string) {
	b.Helper()
	ctx := b.Context()
	call := tools.ToolCall{Arguments: tools.ToolParameters{"query": query, "max_bytes_per_chunk": 768}}
	ws, err := code.NewWorkspace(root)
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if err := ws.Close(); err != nil {
			b.Error(err)
		}
	}()
	if phase != "cold" {
		measureRetrieval(ctx, b, ws, call)
	}
	samples := make([]time.Duration, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if phase != "warm" {
			b.StopTimer()
			if phase == "cold" {
				if err := ws.Close(); err != nil {
					b.Fatal(err)
				}
				ws, err = code.NewWorkspace(root)
				if err != nil {
					b.Fatal(err)
				}
			} else {
				writeRetrievalSource(b, root, 73, i+1)
			}
			b.StartTimer()
		}
		start := time.Now()
		measureRetrieval(ctx, b, ws, call)
		samples[i] = time.Since(start)
	}
	b.StopTimer()
	slices.Sort(samples)
	b.ReportMetric(float64(samples[(b.N-1)/2].Microseconds()), "p50-us")
	b.ReportMetric(float64(samples[(95*b.N-1)/100].Microseconds()), "p95-us")
	runtime.KeepAlive(ws)
}

func measureRetrieval(ctx context.Context, b *testing.B, ws code.Workspace, call tools.ToolCall) {
	b.Helper()
	result, err := code.NewRetrieveCodeTool(ws).Execute(ctx, call)
	if err != nil {
		b.Fatal(err)
	}
	if !result.Success {
		b.Fatal(result.Error)
	}
	if len(result.Data.(code.RetrieveCodeResult).String()) == 0 {
		b.Fatal("missing rendered result")
	}
}
