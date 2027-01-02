package budget

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func taskBudgetAt(now time.Time) *Capability {
	return New(func() time.Time { return now }, systemclock.System{})
}

func TestEffectAdmitsOnlyACanonicalDeadlineInsideItsWindow(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	at := func(offset int64) string { return strconv.FormatInt(now.UnixMilli()+offset, 10) }
	for _, millis := range []string{"", "0", "-1", "+" + at(29000), "0" + at(29000), at(29000) + " ", "1.5", "9223372036854775808", at(29001), at(2000), at(0), at(-1)} {
		if budgeted, err := taskBudgetAt(now).Effect(context.Background(), millis); budgeted != nil || err != domain.ErrInvalid {
			t.Fatal("admitted", millis, err)
		}
	}
	for _, offset := range []int64{29000, 2001} {
		budgeted, err := taskBudgetAt(now).Effect(context.Background(), at(offset))
		if err != nil {
			t.Fatal(offset, err)
		}
		ctx, cancel := budgeted.Context, budgeted.Cancel
		deadline, _ := ctx.Deadline()
		if !deadline.Equal(now.Add(time.Duration(offset)*time.Millisecond)) || ctx.Value(executionKey{}) != deadline.Add(-2*time.Second) {
			t.Fatal(offset, deadline)
		}
		cancel()
	}
}
