package turn

import (
	"reflect"
	"testing"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An unknown source carries no claim: admitted and observed values stay absent
// and a fact without a source is reported as unknown.
func TestChatEvidenceOmitsUnknownSources(t *testing.T) {
	selection := conversation.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low", Mode: "standard", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
	admitted := selection
	admitted.ModelID = "admitted"
	evidence := conversation.SelectionEvidence{Requested: selection, Admitted: admitted, AdmissionSource: "unknown", ObservationSource: "unknown", PinnedSource: "pinned", ResolutionSource: "configured", EvidenceID: "evidence",
		Resolution: conversation.ModelResolution{RequestedAlias: "alias", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: selection, ConfigSHA256: "digest", TranslationID: "translation"}}
	wantSelection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "account", ModelId: "model", Effort: "low", Mode: "standard", ToolsEnabled: true, ConnectorId: "connector", ConnectorGrantId: "grant"}
	want := wire.ChatSelectionEvidence{PinnedSource: "pinned", Requested: wantSelection, ResolutionSource: "configured", AdmissionSource: "unknown", ObservationSource: "unknown", EvidenceId: "evidence",
		Resolution: wire.BrowserResolution{RequestedAlias: "alias", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: wantSelection, ConfigSHA256: "digest", TranslationId: "translation"}}
	if got := wireEvidence(evidence); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	evidence.AdmissionSource, evidence.ObservationSource = "owner-approved", "public-control"
	evidence.Observed = conversation.SelectionFacts{Model: conversation.ControlFact{Source: "public-control", Value: "model", Literal: "Model"}, Effort: conversation.ControlFact{Value: "effort", Literal: "Effort"}, ObservedAtMillis: 9007199254740993}
	got := wireEvidence(evidence)
	if got.Admitted == nil || got.Admitted.ModelId != "admitted" || got.Observed == nil {
		t.Fatalf("%+v", got)
	}
	facts := wire.BrowserSelectionFacts{Model: wire.BrowserControlFact{Source: "public-control", Value: "model", Literal: "Model"}, Effort: wire.BrowserControlFact{Source: "unknown", Value: "effort", Literal: "Effort"}, Mode: wire.BrowserControlFact{Source: "unknown"}, Connector: wire.BrowserControlFact{Source: "unknown"}, ObservedAtMillis: "9007199254740993"}
	if *got.Observed != facts {
		t.Fatalf("%+v", *got.Observed)
	}
}
