package taskfixture

import (
	"testing"

	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// An option changes the selection that both the pipe and the client hold.
func TestASelectionOptionReachesTheComposedTurn(t *testing.T) {
	f := TaskIngressTestSetupProfile(t, false, "fixture-profile", func(s *selectionclient.Selection) { s.FullShell = true })
	if !f.Pipe.Selection.FullShell || f.Route == nil || f.Client == nil {
		t.Fatal("composition and selection", f.Pipe.Selection.FullShell)
	}
	// The client refuses without the option, and the pipe a selection that differs from its own.
	if can, err := f.Client.Supports(t.Context(), f.Authority.Binding); err != nil || !can.Create {
		t.Fatal("the composed client does not hold the option", can, err)
	}
}
