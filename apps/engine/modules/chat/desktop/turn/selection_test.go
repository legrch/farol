package turn

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Every field has its own value, so a dropped or swapped field fails.
func TestSelectionResolutionAndCaptureKeepEveryField(t *testing.T) {
	in := wire.BrowserSelection{Provider: "provider", Alias: "alias", AccountId: "account", ModelId: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorId: "connector", ConnectorGrantId: "grant"}
	want := selection.Selection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
	if got := chosen(in); got != want {
		t.Fatal(got)
	}
	resolved := wire.BrowserResolution{RequestedAlias: "requested-alias", RequestedExecutor: "executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", Resolved: in, ConfigSHA256: "config", TranslationId: "translation"}
	if got := resolution(resolved); got != (selection.ModelResolution{RequestedAlias: "requested-alias", RequestedExecutor: "executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", Resolved: want, ConfigSHA256: "config", TranslationID: "translation"}) {
		t.Fatal(got)
	}
	if got := controls(wire.BrowserRequiredControls{Model: true, Mode: true}); got != (selection.RequiredControls{Model: true, Mode: true}) {
		t.Fatal(got)
	}
	capture := client.ModelSelectionCapture{
		Selection:  selection.Selection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"},
		Resolution: selection.ModelResolution{RequestedAlias: "requested-alias", RequestedExecutor: "executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", ConfigSHA256: "config", TranslationID: "translation"},
		Required:   selection.RequiredControls{Model: true, Mode: true},
	}
	gotSelection, gotResolution, required := WireCapture(capture)
	if gotSelection != in || gotResolution != resolved || required != (wire.BrowserRequiredControls{Model: true, Mode: true}) {
		t.Fatal(gotSelection, gotResolution, required)
	}
}
