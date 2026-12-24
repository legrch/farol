package conversation

import (
	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// wireEvidence omits the admitted selection and the observed facts when their
// source is unknown: an unknown source carries no claim to render.
func wireEvidence(evidence conversationct.SelectionEvidence) wire.ChatSelectionEvidence {
	resolution := evidence.Resolution
	out := wire.ChatSelectionEvidence{PinnedSource: evidence.PinnedSource, Requested: wireSelection(evidence.Requested), Resolution: wire.BrowserResolution{RequestedAlias: resolution.RequestedAlias, RequestedExecutor: resolution.RequestedExecutor, RequestedEffort: resolution.RequestedEffort, RequestedMode: resolution.RequestedMode, Resolved: wireSelection(resolution.Resolved), ConfigSHA256: resolution.ConfigSHA256, TranslationId: resolution.TranslationID}, ResolutionSource: evidence.ResolutionSource, AdmissionSource: evidence.AdmissionSource, ObservationSource: evidence.ObservationSource, EvidenceId: evidence.EvidenceID}
	if evidence.AdmissionSource != "unknown" {
		admitted := wireSelection(evidence.Admitted)
		out.Admitted = &admitted
	}
	if evidence.ObservationSource != "unknown" {
		observed := wireFacts(evidence.Observed)
		out.Observed = &observed
	}
	return out
}

func wireSelection(selection conversationct.Selection) wire.BrowserSelection {
	return wire.BrowserSelection{Provider: selection.Provider, Alias: selection.Alias, AccountId: selection.AccountID, ModelId: selection.ModelID, Effort: selection.Effort, Mode: selection.Mode, ToolsEnabled: selection.ToolsEnabled, ConnectorId: selection.ConnectorID, ConnectorGrantId: selection.ConnectorGrantID}
}

// wireFacts reports a fact without a source as unknown.
func wireFacts(facts conversationct.SelectionFacts) wire.BrowserSelectionFacts {
	fact := func(value conversationct.ControlFact) wire.BrowserControlFact {
		if value.Source == "" {
			value.Source = "unknown"
		}
		return wire.BrowserControlFact{Source: value.Source, Value: value.Value, Literal: value.Literal}
	}
	return wire.BrowserSelectionFacts{Model: fact(facts.Model), Effort: fact(facts.Effort), Mode: fact(facts.Mode), Connector: fact(facts.Connector), ObservedAtMillis: desktop.Decimal(facts.ObservedAtMillis)}
}
