package turn

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Every field has its own value, so a dropped or swapped field fails.
func TestSelectionResolutionAndCaptureKeepEveryField(t *testing.T) {
	in := wire.BrowserSelection{Provider: "provider", Alias: "alias", AccountId: "account", ModelId: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorId: "connector", ConnectorGrantId: "grant"}
	want := conversation.Selection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
	if got := Selection(in); got != want {
		t.Fatal(got)
	}
	resolution := wire.BrowserResolution{RequestedAlias: "requested-alias", RequestedExecutor: "executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", Resolved: in, ConfigSHA256: "config", TranslationId: "translation"}
	if got := Resolution(resolution); got != (conversation.ModelResolution{RequestedAlias: "requested-alias", RequestedExecutor: "executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", Resolved: want, ConfigSHA256: "config", TranslationID: "translation"}) {
		t.Fatal(got)
	}
	capture := client.ModelSelectionCapture{
		Selection:  selection.Selection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"},
		Resolution: selection.ModelResolution{RequestedAlias: "requested-alias", RequestedExecutor: "executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", ConfigSHA256: "config", TranslationID: "translation"},
		Required:   selection.RequiredControls{Model: true, Mode: true},
	}
	selection, resolved, required := WireCapture(capture)
	if selection != in || resolved != resolution || required != (wire.BrowserRequiredControls{Model: true, Mode: true}) {
		t.Fatal(selection, resolved, required)
	}
}
