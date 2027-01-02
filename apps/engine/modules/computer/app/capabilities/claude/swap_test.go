package claude

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestAFailedExchangeRetires(t *testing.T) {
	gate := &approvalGate{fail: true}
	c := compose(gate)
	d := withClaude(t, authority.WorkspaceCommands)
	c.Refresh(t.Context(), d)
	gate.fail = false
	c.Refresh(t.Context(), d)
	expectClaude(t, c, "")
	if gate.calls != 1 {
		t.Fatal("a retired projection reached the Store", gate.calls)
	}
}
