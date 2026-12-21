package compact_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/compact"
)

func TestTieredRetainsBoundedResultGetReference(t *testing.T) {
	history, store, _ := programRecoveryHistory(t)
	t.Cleanup(store.Close)
	const marker = `Read with result_get(handle="tr1_fixture", offset=0).`
	for i, msg := range history {
		if msg.ToolCallID == "overflow" {
			history[i].Content = strings.Repeat("before", 1500) + marker + strings.Repeat(" after", 40)
		}
	}
	compactor := compact.Tiered{TargetBytes: 12000}
	result, err := compactor.Compact(t.Context(), history, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, repaired := compact.RepairToolPairing(result.History); repaired != 0 {
		t.Fatal("lost tool pairing")
	}
	for _, msg := range result.History {
		if msg.ToolCallID == "overflow" {
			if !strings.Contains(msg.Content, marker) || len(msg.Content) > 1024 {
				t.Fatalf("reference lost or unbounded (%d bytes)", len(msg.Content))
			}
			return
		}
	}
	t.Fatal("missing captured tool message")
}
