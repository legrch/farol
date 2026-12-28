package intent

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

func TestPromotedSelectionAndResolutionKeepEveryField(t *testing.T) {
	selected := peer.IntentSelection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
	want := conversation.Selection{Provider: "provider", Alias: "alias", AccountID: "account", ModelID: "model", Effort: "effort", Mode: "mode", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
	if got := selection(selected); got != want {
		t.Fatalf("%+v", got)
	}
	got := resolution(peer.IntentResolution{RequestedAlias: "a", RequestedExecutor: "x", RequestedEffort: "e", RequestedMode: "m", Resolved: selected, ConfigSHA256: "sha", TranslationID: "t"})
	if got != (conversation.ModelResolution{RequestedAlias: "a", RequestedExecutor: "x", RequestedEffort: "e", RequestedMode: "m", Resolved: want, ConfigSHA256: "sha", TranslationID: "t"}) {
		t.Fatalf("%+v", got)
	}
}
