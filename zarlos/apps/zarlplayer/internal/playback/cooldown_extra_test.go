package playback_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func TestLongRetryAfterIsNeverShortened(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		minimum      time.Duration
	}{
		{"seconds", "86400", 24*time.Hour - time.Minute},
		{"http date", time.Now().Add(6 * time.Hour).UTC().Format(http.TimeFormat), 5*time.Hour + 59*time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", tc.header)
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer server.Close()
			dir := t.TempDir()
			client := &http.Client{Transport: playback.NewCooldownTransport(http.DefaultTransport, dir)}
			resp, err := client.Get(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			raw, err := os.ReadFile(filepath.Join(dir, "cooldowns.json"))
			if err != nil {
				t.Fatal(err)
			}
			var deadlines map[string]time.Time
			if err := json.Unmarshal(raw, &deadlines); err != nil {
				t.Fatal(err)
			}
			if delay := time.Until(deadlines[resp.Request.URL.Hostname()]); delay < tc.minimum {
				t.Fatalf("shortened deadline: %v", delay)
			}
		})
	}
}
func TestCooldownSurvivesRestart(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "86400")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	dir := t.TempDir()
	client := &http.Client{Transport: playback.NewCooldownTransport(http.DefaultTransport, dir)}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	restored := &http.Client{Transport: playback.NewCooldownTransport(http.DefaultTransport, dir)}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if _, err := restored.Do(request); err == nil {
		t.Fatal("persisted cooldown ignored")
	}
	if calls.Load() != 1 {
		t.Fatal("request sent during persisted deadline")
	}
}

func TestForegroundCancellationAbortsRequest(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done() }))
	defer server.Close()
	owner, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := playback.NewOwnedCooldownTransport(owner, http.DefaultTransport, "")
	client := &http.Client{Transport: transport}
	finished := make(chan error, 1)
	go func() { _, err := client.Get(server.URL); finished <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request never started")
	}
	cancel()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("canceled foreground request succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("HTTP request survived foreground cancellation")
	}
}
