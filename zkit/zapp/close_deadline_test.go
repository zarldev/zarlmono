package zapp_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zkit/zapp"
)

func TestCloseDeadlineDuringPersistenceSkipsDependencies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := zapp.New(testProgram{name: "cleanup"})
		var entered, closed bool
		for _, name := range []string{"workspace", "session store"} {
			if err := app.AddCloser(name, zapp.CloseFunc(func() error { closed = true; return nil })); err != nil {
				t.Fatal(err)
			}
		}
		if err := app.AddContextCloser("session persistence", zapp.ContextCloseFunc(func(ctx context.Context) error {
			entered = true
			<-ctx.Done()
			return ctx.Err()
		})); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		err := app.Close(ctx)
		if !entered || closed || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("entered=%t dependencies closed=%t error=%v", entered, closed, err)
		}
		for _, name := range []string{"workspace", "session store", "session persistence"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("missing %s: %v", name, err)
			}
		}
		if err := app.Close(t.Context()); err != nil || closed {
			t.Fatalf("second close retried a skipped dependency: %v", err)
		}
	})
}
