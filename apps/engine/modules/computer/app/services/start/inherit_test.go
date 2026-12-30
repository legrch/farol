package start

import (
	"context"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"testing"
	"time"
)

// The start in the place of one that a lost core ran takes a restart, and every
// automatic start after it does not. Without one left nothing is started: the
// saved runtime is withdrawn, and the owner's start goes on.
func TestASuccessorsStartCountsWithTheRestarts(t *testing.T) {
	for taken := range connector.RestartLimit + 1 {
		w, s := newWorld(t, "ready")
		w.opened = nil
		s.deps.Now = func() time.Time { return time.Unix(1_000, 0) }
		var restarts connector.Restarts
		for number := range taken {
			restarts[number] = s.deps.Now().UnixMilli()
		}
		if _, err := s.Inherit(context.Background(), InheritCommand{Restarts: restarts, Successor: true}); err != nil {
			t.Fatal(err)
		}
		outcome := run(t, s, StartCommand{Intent: connector.ResumeAtLaunch})
		state, err := s.State(context.Background(), StateQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if taken < connector.RestartLimit {
			if outcome.Status != connector.RecordDone || state.KeepsStopping || state.Restarts[taken] == 0 {
				t.Fatal(taken, outcome.Status, outcome.Code, state)
			}
			continue
		}
		if outcome.Status != connector.RecordRefused || outcome.Code != string(connector.RefusedRecovery) || !state.KeepsStopping ||
			state.Restarts != restarts || w.runtime(t) != nil || len(w.opened) != 0 {
			t.Fatal(outcome.Status, outcome.Code, state, w.calls())
		}
		if again := run(t, s, StartCommand{}); again.Status != connector.RecordDone {
			t.Fatal("the owner's start:", again.Status, again.Code)
		}
	}
}
