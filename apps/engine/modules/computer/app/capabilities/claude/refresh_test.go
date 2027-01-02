package claude

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestRefreshPublishesTheAdoptedChoices(t *testing.T) {
	gate := &approvalGate{}
	c := compose(gate)
	d := withClaude(t, authority.WorkspaceCommands)
	changed := c.Changed()
	c.Refresh(t.Context(), d)
	if !closed(changed) {
		t.Fatal("no signal of the publication")
	}
	expectClaude(t, c, authority.WorkspaceCommands)
	changed = c.Changed()
	c.Refresh(t.Context(), d)
	if closed(changed) || gate.calls != 1 {
		t.Fatal("the same document was published again", gate.calls)
	}
	c.Refresh(t.Context(), nil)
	expectClaude(t, c, "")
}

// Both projections are empty, and the saved choice still moved.
func TestRefreshSignalsAGenerationBetweenEmptyChoices(t *testing.T) {
	c := compose(&approvalGate{})
	off, err := settings.ChangeClaude(claude.Default())(withClaude(t, authority.WorkspaceCommands))
	if err != nil {
		t.Fatal(err)
	}
	c.Refresh(t.Context(), nil)
	changed := c.Changed()
	c.Refresh(t.Context(), off)
	if !closed(changed) {
		t.Fatal("the new generation was not signalled")
	}
}
