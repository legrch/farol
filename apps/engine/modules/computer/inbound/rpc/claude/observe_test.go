package claude

import (
	"testing"
	"testing/synctest"
	"time"

	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func TestObserveAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := New(claudesvc.New(claudesvc.Deps{}))
		until := time.Now().Add(20 * time.Millisecond)
		result, err := server.Observe(t.Context(), &computerv1.ClaudeObserveRequest{
			After:          1,
			DeadlineMillis: uint64(until.UnixMilli()),
		})
		if err != nil || result.Generation != 1 || result.State != "off" || time.Now().UnixMilli() < until.UnixMilli() {
			t.Fatal(result, err)
		}
	})
}
