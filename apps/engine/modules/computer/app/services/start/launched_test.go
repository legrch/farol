package start

import (
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// A launch that started nothing leaves its place to no later automatic start.
func TestNoStartAfterTheLaunchCountsAsASuccessors(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.opened = nil
	s.Inherit(connector.Restarts{}, true)
	s.Launched()
	outcome := run(t, s, connector.ResumeAtLaunch)
	state := s.State()
	if outcome.Status != connector.RecordDone || state.Restarts != (connector.Restarts{}) {
		t.Fatal(outcome.Status, outcome.Code, state.Restarts)
	}
}
