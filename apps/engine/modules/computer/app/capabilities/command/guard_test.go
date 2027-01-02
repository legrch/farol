package command

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestGuardIsTheLiveReadAuthority(t *testing.T) {
	h := newHarness(t)
	lease := reader{caller: identity.ChatGPT}
	g := h.c.guard(lease, "operation", nil)
	if g.ProcessReader != lease || g.c != h.c || g.operation != "operation" || g.original != nil {
		t.Fatal("guard changed the admitted selection")
	}
}

// reader is an admitted lease with the read scope of one connection.
type reader struct {
	capabilityport.Execution
	connection string
	caller     identity.Client
}

func (r reader) ConnectorScope() process.ReadScope {
	return process.ReadScope{
		Host:         connector.Host{Client: r.caller},
		ConnectionID: r.connection,
	}
}
