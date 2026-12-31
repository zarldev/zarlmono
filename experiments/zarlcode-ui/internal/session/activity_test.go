package session_test

import (
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

func TestCallControlClassification(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"agent_spawn", true},
		{"agent_await", true},
		{"agent_status", true},
		{"agent_stop", true},
		{"list_agent_tasks", true},
		{"agent_completion", true},
		{"bash", false},
		{"edit", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := (session.Call{Name: test.name}).IsControl(); got != test.want {
				t.Fatalf("IsControl() = %t, want %t", got, test.want)
			}
		})
	}
}
