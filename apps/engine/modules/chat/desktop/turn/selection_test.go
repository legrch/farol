package turn

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Every field has its own value, so a dropped or swapped field fails.
func TestSelectionAndResolutionKeepEveryField(t *testing.T) {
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
}
