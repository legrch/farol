package taskfixture

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

// An option changes the selection that both the pipe and the client hold.
func TestASelectionOptionReachesTheComposedTurn(t *testing.T) {
	composed := 0
	compose := func(delegation.Inputs, control.Parent) (*delegation.Ingress, error) {
		composed++
		return nil, nil
	}
	f := TaskIngressTestSetupProfile(t, compose, false, "fixture-profile", func(s *codexclient.Selection) { s.FullShell = true })
	if composed != 1 || !f.Pipe.Selection.FullShell {
		t.Fatal("composition and selection", composed, f.Pipe.Selection.FullShell)
	}
}
