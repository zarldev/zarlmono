package ui_test

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type retrievalCall struct {
	kind  music.Kind
	id    string
	query music.Query
}
type retrievalSnapshot struct {
	result music.Result
	err    error
}
type retrievalUIService struct {
	driverService
	mu        sync.Mutex
	snapshots map[music.Kind]map[string]retrievalSnapshot
	calls     []retrievalCall
}

func (s *retrievalUIService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, retrievalCall{kind, id, q})
	if entries := s.snapshots[kind]; entries != nil {
		if v, ok := entries[id]; ok {
			return v.result, v.err
		}
	}
	return s.driverService.Get(ctx, kind, id, q)
}
func (s *retrievalUIService) set(kind music.Kind, id string, r music.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshots == nil {
		s.snapshots = make(map[music.Kind]map[string]retrievalSnapshot)
	}
	if s.snapshots[kind] == nil {
		s.snapshots[kind] = make(map[string]retrievalSnapshot)
	}
	s.snapshots[kind][id] = retrievalSnapshot{result: r}
}
func (s *retrievalUIService) requests(kind music.Kind, id string) []music.Query {
	s.mu.Lock()
	defer s.mu.Unlock()
	var queries []music.Query
	for _, c := range s.calls {
		if c.kind == kind && c.id == id {
			queries = append(queries, c.query)
		}
	}
	return queries
}
func publicSession(t *testing.T, s *retrievalUIService) *driver { return retrievalSession(t, s) }
func retrievalSession(t *testing.T, s music.Service) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) < 3 {
		t.Fatal("missing startup library and timer commands")
	}
	d.send(batch[0]())
	d.resize(90, 25)
	return d
}
func realAsyncGetUpdatedChannels(t *testing.T, d *driver, s *retrievalUIService, kind music.Kind, id string, previous int, marker string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pulseRetrieval(d)
		if len(s.requests(kind, id)) > previous && (marker == "" || strings.Contains(d.view(), marker)) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("updated Get not visible: kind=%v id=%s previous=%d view:\n%s", kind, id, previous, d.view())
}

func pulseRetrieval(d *driver) {
	d.t.Helper()
	init := d.model.Init()().(tea.BatchMsg)
	command := d.send(init[2]())
	if command == nil {
		return
	}
	batch, ok := command().(tea.BatchMsg)
	if !ok {
		d.t.Fatalf("unexpected timer command %T", command())
	}
	for _, cmd := range batch[1:] {
		if cmd != nil {
			d.run(cmd)
		}
	}
}
func retrievalMenu(d *driver, index int) {
	d.t.Helper()
	d.key("m")
	for range index {
		d.key("down")
	}
	d.key("enter")
}
