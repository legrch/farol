package bridge

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	systemclock "github.com/legrch/farol/pkg/clock"
)

// The limit question waits behind the session's work for limitBound at most: a
// start that has no answer goes on to the Open, which decides.
func TestTheLimitQuestionIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sessions := &startSessions{limit: func(ctx context.Context) (*time.Time, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		s := New(Deps{
			Sessions:  sessions,
			Deadlines: systemclock.System{},
		})
		began := time.Now()
		if reached := s.LimitReached(context.Background()); reached != nil || time.Since(began) != limitBound {
			t.Fatal(time.Since(began))
		}
	})
}
