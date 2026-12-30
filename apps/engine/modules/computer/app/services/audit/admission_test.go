package audit

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestALaunchWithoutADirectoryRefusesEveryCall(t *testing.T) {
	s := New(Dependencies{Clock: &clock{start}, Gate: &sync.Mutex{}})
	ctx := context.Background()
	_, a := s.Append(ctx, AppendCommand{})
	_, b := s.Label(ctx, LabelCommand{})
	_, c := s.Flush(ctx, FlushCommand{})
	_, d := s.Snapshot(ctx, SnapshotQuery{})
	_, e := s.lookup(ctx, LookupQuery{}, nil)
	_, f := s.Observe(ctx, ObserveCommand{})
	_, g := s.Stop(ctx, StopCommand{})
	_, h := s.Stopped(ctx, StoppedCommand{})
	_, i := s.Retained(ctx, RetainedQuery{})
	for n, err := range []error{a, b, c, d, e, f, g, h, i} {
		if !errors.Is(err, errUnavailable) {
			t.Error(n, err)
		}
	}
}

func TestACanceledCallStartsNothing(t *testing.T) {
	s, store, _ := composed(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Append(ctx, AppendCommand{Items: []Item{{Event: entry(t, 1, nil)}}}); err == nil || store.appends != 0 {
		t.Fatal(err, store.appends)
	}
}
