//go:build darwin || linux

package continuity_test

import (
	"reflect"
	"testing"

	chat "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
)

// A second event never takes back a compaction that is running. In its process
// the lane of the task holds the call off; a caller with lanes of its own is
// held off by the lease of the session.
func TestASecondEventLeavesARunningCompactionAlone(t *testing.T) {
	for _, point := range []string{"request stored", "attempt stored", "before the press", "the press granted"} {
		t.Run(point, func(t *testing.T) {
			c := faulty(t)
			continuity := begun(t, c)
			start := func(continuity *chat.Continuity) {
				_, _ = continuity.Restore(ctx, chat.RestoreCommand{Tasks: []string{"thread-1"}, Loaded: true, ModelID: binding.ModelID})
			}
			ran := false
			c.at, c.during = point, func() {
				ran = true
				before, _, err := c.Load(ctx, binding)
				if err != nil {
					t.Fatal(err)
				}
				// The same process: a turn is refused and a start passes by.
				if ordinary(continuity) == nil {
					t.Error("a turn went through")
				}
				start(continuity)
				// Another caller reaches the lease.
				other := begun(t, c)
				start(other)
				if ordinary(other) == nil || replace(other, later("turn-3", "message-3")) == nil {
					t.Error("went past a running compaction")
				}
				_, _ = other.Delete(ctx, chat.DeleteCommand{TaskID: binding.TaskID, ModelID: binding.ModelID})
				after, _, err := c.Load(ctx, binding)
				if err != nil || !reflect.DeepEqual(before, after) {
					t.Errorf("changed %+v to %+v: %v", before, after, err)
				}
			}
			if err := replace(continuity, compaction); err != nil || !ran || c.sends() != 1 {
				t.Fatal(err, ran, c.effects())
			}
			c.takes(t, continuity, "checkpoint-1")
		})
	}
}
