package exchange

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Every field holds its own value, so a crossed or dropped field changes bytes.
func pinnedSelection(prefix string) selection.Selection {
	return selection.Selection{
		Provider:         prefix + "-provider",
		Alias:            prefix + "-alias",
		AccountID:        prefix + "-account",
		ModelID:          prefix + "-model",
		Effort:           prefix + "-effort",
		Mode:             prefix + "-mode",
		ToolsEnabled:     true,
		ConnectorID:      prefix + "-connector",
		ConnectorGrantID: prefix + "-grant",
	}
}

func TestSelectionMappingNamesAnAbsentFactSourceUnknown(t *testing.T) {
	if got := fromSelection(toSelection(pinnedSelection("selection"))); got != pinnedSelection("selection") {
		t.Fatalf("%#v", got)
	}
	if got := toFact(selection.ControlFact{
		Value:   "value",
		Literal: "literal",
	}); got != (wire.BrowserControlFact{
		Source:  "unknown",
		Value:   "value",
		Literal: "literal",
	}) {
		t.Fatalf("%#v", got)
	}
	required := selection.RequiredControls{
		Model: true,
		Mode:  true,
	}
	if got := fromRequired(toRequired(required)); got != required {
		t.Fatalf("%#v", got)
	}
}
