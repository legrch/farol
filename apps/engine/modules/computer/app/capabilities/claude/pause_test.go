package claude

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestPauseWithdrawsOnlyWhatWouldChange(t *testing.T) {
	gate := &approvalGate{}
	c := compose(gate)
	d := withClaude(t, authority.WorkspaceCommands)
	c.Refresh(t.Context(), d)
	changed := c.Changed()
	c.Pause(t.Context(), d)
	if closed(changed) || gate.calls != 1 {
		t.Fatal("the same choices were paused", gate.calls)
	}
	expectClaude(t, c, authority.WorkspaceCommands)
	c.Pause(t.Context(), withClaude(t, authority.NoCommands))
	if !closed(changed) || gate.calls != 2 {
		t.Fatal("no pause", gate.calls)
	}
	expectClaude(t, c, "")
}
