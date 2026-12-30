package start

import (
	"context"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"testing"
)

// A launch that started nothing leaves its place to no later automatic start.
func TestNoStartAfterTheLaunchCountsAsASuccessors(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.opened = nil
	if _, err := s.Inherit(context.Background(), InheritCommand{Successor: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Launched(context.Background(), LaunchedCommand{}); err != nil {
		t.Fatal(err)
	}
	outcome := run(t, s, StartCommand{Intent: connector.ResumeAtLaunch})
	state, err := s.State(context.Background(), StateQuery{})
	if err != nil || outcome.Status != connector.RecordDone || state.Restarts != (connector.Restarts{}) {
		t.Fatal(outcome.Status, outcome.Code, state.Restarts, err)
	}
}
