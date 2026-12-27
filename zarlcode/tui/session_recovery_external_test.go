package tui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/tui"
)

func TestTransientStorageFailureKeepsRetryAvailable(t *testing.T) {
	ui := tui.New()
	ui.SetTransientStorageFailureForTest("busy-session", "save session: database is locked")

	if !ui.SessionSaveRetryAvailableForTest() {
		t.Fatal("transient storage failure made retry unavailable")
	}
	const want = "Session storage is busy; retry save when the other writer has finished."
	if got := ui.SessionSaveRetryReasonForTest(); got != want {
		t.Fatalf("retry reason = %q, want %q", got, want)
	}
}
