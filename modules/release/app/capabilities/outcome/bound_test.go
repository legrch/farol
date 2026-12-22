package outcome_test

import (
	"context"
	"errors"
	"github.com/legrch/farol/modules/release/app/capabilities/outcome"
	"testing"
	"time"
)

type deadlineContext struct {
	context.Context
	deadline time.Time
}

func (c deadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestUpdaterBoundEnforcesTheFixedBound(t *testing.T) {
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	ctx := context.Background()
	if err := outcome.Bound(ctx, now.Add(time.Second), clock); err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // A nil context is the refused input.
	if err := outcome.Bound(nil, now.Add(time.Second), clock); err == nil || updaterUncertain(t, err) {
		t.Fatalf("nil context %v", err)
	}
	if err := outcome.Bound(ctx, time.Time{}, clock); err == nil || updaterUncertain(t, err) {
		t.Fatalf("zero bound %v", err)
	}
	if err := outcome.Bound(ctx, now, clock); !errors.Is(err, context.DeadlineExceeded) || updaterUncertain(t, err) {
		t.Fatalf("elapsed bound %v", err)
	}
	// A context deadline that already passed is late even when its timer lags.
	if err := outcome.Bound(deadlineContext{ctx, now}, now.Add(time.Second), clock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lagging deadline %v", err)
	}
	canceled, cancel := context.WithCancelCause(ctx)
	cause := errors.New("private cause")
	cancel(cause)
	if err := outcome.Bound(canceled, now.Add(time.Second), clock); !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || !updaterUncertain(t, err) {
		t.Fatalf("canceled %v", err)
	}
	calls := 0
	_ = outcome.Bound(deadlineContext{ctx, now.Add(time.Hour)}, now.Add(time.Second), func() time.Time { calls++; return now })
	if calls != 2 {
		t.Fatalf("the bound and the deadline each read the clock: %d reads", calls)
	}
}
