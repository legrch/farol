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
	var inputs delegation.Inputs
	compose := func(got delegation.Inputs, _ control.Parent) (*delegation.Ingress, error) {
		composed++
		inputs = got
		return nil, nil
	}
	f := TaskIngressTestSetupProfile(t, compose, false, "fixture-profile", func(s *codexclient.Selection) { s.FullShell = true })
	if composed != 1 || !f.Pipe.Selection.FullShell {
		t.Fatal("composition and selection", composed, f.Pipe.Selection.FullShell)
	}
	if inputs.Codex == nil {
		t.Fatal("composition received no client")
	}
	// The client refuses without the option, and the pipe a selection that differs from its own.
	if can, err := inputs.Codex.Supports(t.Context(), inputs.Binding); err != nil || !can.Create {
		t.Fatal("the composed client does not hold the option", can, err)
	}
}
