package browser

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	port "github.com/legrch/farol/modules/chat/app/port/browser"
)

// Every field holds its own value, so a crossed or dropped field changes bytes.
func pinnedSelection(prefix string) port.Selection {
	return port.Selection{Provider: prefix + "-provider", Alias: prefix + "-alias", AccountID: prefix + "-account", ModelID: prefix + "-model", Effort: prefix + "-effort", Mode: prefix + "-mode", ToolsEnabled: true, ConnectorID: prefix + "-connector", ConnectorGrantID: prefix + "-grant"}
}

func TestSelectionMappingNamesAnAbsentFactSourceUnknown(t *testing.T) {
	if got := fromSelection(toSelection(pinnedSelection("selection"))); got != pinnedSelection("selection") {
		t.Fatalf("%#v", got)
	}
	if got := toFact(port.ControlFact{Value: "value", Literal: "literal"}); got != (wire.BrowserControlFact{Source: "unknown", Value: "value", Literal: "literal"}) {
		t.Fatalf("%#v", got)
	}
	required := port.RequiredControls{Model: true, Mode: true}
	if got := fromRequired(toRequired(required)); got != required {
		t.Fatalf("%#v", got)
	}
}
