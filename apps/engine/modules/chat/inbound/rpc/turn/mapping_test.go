package turn

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Counters beyond the JSON number range cross the wire exactly.
func TestBindingKeepsEveryFieldAndExactCounters(t *testing.T) {
	got := shown[wire.ChatHandle](t, handle("handle", turn.TurnBinding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         9007199254740993,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    18446744073709551615,
	}))
	want := wire.ChatHandle{
		HandleId: "handle",
		Binding: wire.ChatTurnBinding{
			ProfileId:         "profile",
			BackendGeneration: "backend",
			OwnerId:           "owner",
			SessionId:         "session",
			TaskId:            "task",
			TaskEpoch:         "9007199254740993",
			ParticipantId:     "participant",
			TurnId:            "turn",
			OperationId:       "operation",
			TurnGeneration:    "18446744073709551615",
		},
	}
	if got != want {
		t.Fatalf("%+v", got)
	}
}

// Every field has its own value, so a dropped or swapped field fails.
func TestSelectionResolutionAndControlsKeepEveryField(t *testing.T) {
	in := wire.BrowserSelection{
		Provider:         "provider",
		Alias:            "alias",
		AccountId:        "account",
		ModelId:          "model",
		Effort:           "effort",
		Mode:             "mode",
		ToolsEnabled:     true,
		ConnectorId:      "connector",
		ConnectorGrantId: "grant",
	}
	want := selection.Selection{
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
	if got := picked(t, in); got != want || shown[wire.BrowserSelection](t, selected(want)) != in {
		t.Fatal(got)
	}
	resolution := wire.BrowserResolution{
		RequestedAlias:    "requested-alias",
		RequestedExecutor: "executor",
		RequestedEffort:   "requested-effort",
		RequestedMode:     "requested-mode",
		Resolved:          in,
		ConfigSHA256:      "config",
		TranslationId:     "translation",
	}
	held := selection.ModelResolution{
		RequestedAlias:    "requested-alias",
		RequestedExecutor: "executor",
		RequestedEffort:   "requested-effort",
		RequestedMode:     "requested-mode",
		Resolved:          want,
		ConfigSHA256:      "config",
		TranslationID:     "translation",
	}
	if got := publishedResolution(t, resolution); got.ConfigSHA256 != "config" || shown[wire.BrowserResolution](t, resolved(held)) != resolution {
		t.Fatal(got)
	}
	required := selection.RequiredControls{
		Model: true,
		Mode:  true,
	}
	if controls(controlled(required)) != required || shown[wire.BrowserRequiredControls](t, controlled(required)) != (wire.BrowserRequiredControls{
		Model: true,
		Mode:  true,
	}) {
		t.Fatal(controlled(required))
	}
}

// An unknown source carries no claim: admitted and observed values stay absent
// and a fact without a source is reported as unknown.
func TestChatEvidenceOmitsUnknownSources(t *testing.T) {
	chosen := selection.Selection{
		Provider:         "farol",
		Alias:            "chatgpt",
		AccountID:        "account",
		ModelID:          "model",
		Effort:           "low",
		Mode:             "standard",
		ToolsEnabled:     true,
		ConnectorID:      "connector",
		ConnectorGrantID: "grant",
	}
	admitted := chosen
	admitted.ModelID = "admitted"
	e := selection.Evidence{
		Requested:         chosen,
		Admitted:          admitted,
		AdmissionSource:   "unknown",
		ObservationSource: "unknown",
		PinnedSource:      "pinned",
		ResolutionSource:  "configured",
		EvidenceID:        "evidence",
		Resolution: selection.ModelResolution{
			RequestedAlias:    "alias",
			RequestedExecutor: "browser",
			RequestedEffort:   "low",
			RequestedMode:     "standard",
			Resolved:          chosen,
			ConfigSHA256:      "digest",
			TranslationID:     "translation",
		},
	}
	wantSelection := wire.BrowserSelection{
		Provider:         "farol",
		Alias:            "chatgpt",
		AccountId:        "account",
		ModelId:          "model",
		Effort:           "low",
		Mode:             "standard",
		ToolsEnabled:     true,
		ConnectorId:      "connector",
		ConnectorGrantId: "grant",
	}
	want := wire.ChatSelectionEvidence{
		PinnedSource:      "pinned",
		Requested:         wantSelection,
		ResolutionSource:  "configured",
		AdmissionSource:   "unknown",
		ObservationSource: "unknown",
		EvidenceId:        "evidence",
		Resolution: wire.BrowserResolution{
			RequestedAlias:    "alias",
			RequestedExecutor: "browser",
			RequestedEffort:   "low",
			RequestedMode:     "standard",
			Resolved:          wantSelection,
			ConfigSHA256:      "digest",
			TranslationId:     "translation",
		},
	}
	if got := shown[wire.ChatSelectionEvidence](t, Evidence(e)); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	e.AdmissionSource, e.ObservationSource = "owner-approved", "public-control"
	e.Observed = selection.Facts{
		Model: selection.ControlFact{
			Source:  "public-control",
			Value:   "model",
			Literal: "Model",
		},
		Effort: selection.ControlFact{
			Value:   "effort",
			Literal: "Effort",
		},
		ObservedAtMillis: 9007199254740993,
	}
	got := shown[wire.ChatSelectionEvidence](t, Evidence(e))
	if got.Admitted == nil || got.Admitted.ModelId != "admitted" || got.Observed == nil {
		t.Fatalf("%+v", got)
	}
	facts := wire.BrowserSelectionFacts{
		Model: wire.BrowserControlFact{
			Source:  "public-control",
			Value:   "model",
			Literal: "Model",
		},
		Effort: wire.BrowserControlFact{
			Source:  "unknown",
			Value:   "effort",
			Literal: "Effort",
		},
		Mode:             wire.BrowserControlFact{Source: "unknown"},
		Connector:        wire.BrowserControlFact{Source: "unknown"},
		ObservedAtMillis: "9007199254740993",
	}
	if *got.Observed != facts {
		t.Fatalf("%+v", *got.Observed)
	}
}
