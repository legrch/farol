package preservation

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// lagging is a parent whose deadline can move and whose own timer never
// fires; it counts each deadline read.
type lagging struct {
	context.Context
	until time.Time
	reads int
}

func (c *lagging) Deadline() (time.Time, bool) { c.reads++; return c.until, true }

// clock is a fake clock tests move by hand.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func TestBindKeepsOneOriginalAbsoluteBudget(t *testing.T) {
	c := &clock{now: time.Now()}
	original := &lagging{Context: context.Background(), until: c.now.Add(time.Second)}
	bounded, err := Bind(original, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	deadline, ok := bounded.Deadline()
	if !ok || !deadline.Equal(original.until) {
		t.Fatalf("deadline %v, %v", deadline, ok)
	}
	original.until = deadline.Add(time.Hour)
	again, err := Bind(bounded, func() time.Time { t.Fatal("a nested bind read its own clock"); return time.Time{} })
	if until, _ := again.Deadline(); err != nil || !until.Equal(deadline) || original.reads != 1 {
		t.Fatal("nested phase renewed the original budget", err, original.reads)
	}
	c.now = deadline.Add(-time.Nanosecond)
	if again.Err() != nil {
		t.Fatal("budget expired early")
	}
	c.now = deadline
	if original.Err() != nil || again.Err() != context.DeadlineExceeded {
		t.Fatal("a lagging timer or replacement deadline revived a phase")
	}
	if _, err := Bind(again, c.Now); err != recovery.Refused {
		t.Fatal("expired phase admitted more IO", err)
	}
}

func TestBindReportsTheParentsOwnError(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	bounded, err := Bind(&lagging{Context: parent, until: time.Now().Add(time.Hour)}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if bounded.Err() != context.Canceled {
		t.Fatal(bounded.Err())
	}
}

func TestBindRefusesAMissingOrSpentBudget(t *testing.T) {
	cancelled, cancel := context.WithTimeout(context.Background(), time.Hour)
	cancel()
	for name, ctx := range map[string]context.Context{
		"nil":       nil,
		"unbounded": context.Background(),
		"cancelled": cancelled,
		"expired":   &lagging{Context: context.Background(), until: time.Now().Add(-time.Second)},
		"zero":      &lagging{Context: context.Background()},
	} {
		if bounded, err := Bind(ctx, time.Now); err != recovery.Refused || bounded != nil {
			t.Errorf("%s: Bind = %v, %v", name, bounded, err)
		}
	}
	if bounded, err := Bind(&lagging{Context: context.Background(), until: time.Now().Add(time.Hour)}, nil); err != recovery.Refused || bounded != nil {
		t.Errorf("no clock: Bind = %v, %v", bounded, err)
	}
}
