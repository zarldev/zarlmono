package replay_test

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/replay"
)

func TestReplay(t *testing.T) {
	for _, calls := range []int{1, 10, 100, 1000} {
		t.Run(strconv.Itoa(calls), func(t *testing.T) {
			p, err := replay.New(0, calls)
			if err != nil {
				t.Fatal(err)
			}
			for range calls * 4 {
				if err := p.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if !p.Done() || p.Count() != calls || p.Completed() != calls || p.Failures() != (calls+97)/100 || p.Events() != calls*4 {
				t.Fatalf("completed=%d failed=%d", p.Completed(), p.Failures())
			}
			ids := map[string]bool{}
			for i := range calls {
				r := p.Row(i)
				if r.ID == "" || ids[r.ID] || !r.Done || r.Output == "" || r.Failed != (i%100 == 2) || r.Nested != (i%4 != 0) {
					t.Fatalf("row %d: %+v", i, r)
				}
				ids[r.ID] = true
			}
			thread := p.Thread()
			checkpoint, err := thread.CaptureCheckpoint()
			if err != nil {
				t.Fatal(err)
			}
			restored, err := checkpoint.Restore()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(restored.Entries(), thread.Entries()) {
				t.Fatal("checkpoint changed the thread")
			}
		})
	}
}

func BenchmarkBurst(b *testing.B) {
	for _, calls := range []int{10, 100, 1000} {
		b.Run(strconv.Itoa(calls), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				p, err := replay.New(2500, calls)
				if err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				for !p.Done() {
					if err := p.Step(); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
