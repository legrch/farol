package bridge

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// The limit question waits behind the session's work for limitBound at most: a
// start that has no answer goes on to the Open, which decides.
func TestTheLimitQuestionIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sessions := &startSessions{limit: func(ctx context.Context) (time.Time, bool, error) {
			<-ctx.Done()
			return time.Time{}, false, ctx.Err()
		}}
		s := New(Deps{
			Sessions:    sessions,
			WithTimeout: context.WithTimeout,
		})
		began := time.Now()
		if _, reached := s.LimitReached(context.Background()); reached || time.Since(began) != limitBound {
			t.Fatal(time.Since(began))
		}
	})
}
