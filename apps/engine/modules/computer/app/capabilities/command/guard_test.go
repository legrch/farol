package command

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestGuardIsTheLiveReadAuthority(t *testing.T) {
	h := newHarness(t)
	lease := reader{}
	g := h.c.guard(lease, "operation", nil)
	if g.ProcessReader != lease || g.c != h.c || g.operation != "operation" || g.original != nil {
		t.Fatal("guard changed the admitted selection")
	}
}

// reader is an admitted lease with the read scope of one connection.
type reader struct {
	capability.Execution
	connection string
}

func (r reader) ConnectorScope() process.ReadScope {
	return process.ReadScope{ConnectionID: r.connection}
}
