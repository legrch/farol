package start

import (
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
		s.Inherit(capabilityport.InheritParams{
			Restarts:  restarts,
			Successor: true,
		})
		outcome := run(t, s, connector.ResumeAtLaunch)
		state := s.State()
		if taken < connector.RestartLimit {
			if outcome.Status != connector.RecordDone || state.KeepsStopping || state.Restarts[taken] == 0 {
				t.Fatal(taken, outcome.Status, outcome.Code, state)
			}
			continue
		}
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorRecovery) || !state.KeepsStopping ||
			state.Restarts != restarts || w.runtime(t) != nil || len(w.opened) != 0 {
			t.Fatal(outcome.Status, outcome.Code, state, w.calls())
		}
		if again := run(t, s, connector.StartByOwner); again.Status != connector.RecordDone {
			t.Fatal("the owner's start:", again.Status, again.Code)
		}
	}
}
