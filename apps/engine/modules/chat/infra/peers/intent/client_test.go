package intent

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func TestGivenKeepsTheRequestedAndResolvedModelsDistinct(t *testing.T) {
	chosen := selection.Selection{Alias: "requested", ModelID: "first"}
	resolved := selection.Selection{Alias: "resolved", ModelID: "second"}
	in := selection.Capture{Selection: chosen, Required: selection.RequiredControls{Mode: true, Connector: true},
		Resolution: selection.ModelResolution{RequestedAlias: "alias", RequestedExecutor: "executor", RequestedEffort: "effort", RequestedMode: "mode", Resolved: resolved, ConfigSHA256: "config", TranslationID: "translation"}}
	want := intent.Capture{Selection: intent.Selection(chosen), Required: intent.Controls{Mode: true, Connector: true},
		Resolution: intent.Resolution{RequestedAlias: "alias", RequestedExecutor: "executor", RequestedEffort: "effort", RequestedMode: "mode", Resolved: intent.Selection(resolved), ConfigSHA256: "config", TranslationID: "translation"}}
	if got := given(in); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
