package intent

import (
	"testing"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

func TestPromotedSelectionAndResolutionKeepEveryField(t *testing.T) {
	selected := intent.Selection{
		Provider:         "provider",
		Alias:            "alias",
		AccountID:        "account",
		ModelID:          "model",
		Effort:           "effort",
		Mode:             "mode",
		ToolsEnabled:     true,
		ConnectorID:      "connector",
		ConnectorGrantID: "grant",
	}
	want := conversationpeer.Selection{
		Provider:         "provider",
		Alias:            "alias",
		AccountID:        "account",
		ModelID:          "model",
		Effort:           "effort",
		Mode:             "mode",
		ToolsEnabled:     true,
		ConnectorID:      "connector",
		ConnectorGrantID: "grant",
	}
	if got := selection(selected); got != want {
		t.Fatalf("%+v", got)
	}
	got := resolution(intent.Resolution{
		RequestedAlias:    "a",
		RequestedExecutor: "x",
		RequestedEffort:   "e",
		RequestedMode:     "m",
		Resolved:          selected,
		ConfigSHA256:      "sha",
		TranslationID:     "t",
	})
	if got != (conversationpeer.ModelResolution{
		RequestedAlias:    "a",
		RequestedExecutor: "x",
		RequestedEffort:   "e",
		RequestedMode:     "m",
		Resolved:          want,
		ConfigSHA256:      "sha",
		TranslationID:     "t",
	}) {
		t.Fatalf("%+v", got)
	}
}
