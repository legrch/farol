package turn

import (
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// wireEvidence omits the admitted selection and the observed facts when their
// source is unknown: an unknown source carries no claim to render.
func wireEvidence(e conversation.SelectionEvidence) wire.ChatSelectionEvidence {
	r := e.Resolution
	out := wire.ChatSelectionEvidence{PinnedSource: e.PinnedSource, Requested: wireSelection(e.Requested), Resolution: wire.BrowserResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: wireSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationId: r.TranslationID}, ResolutionSource: e.ResolutionSource, AdmissionSource: e.AdmissionSource, ObservationSource: e.ObservationSource, EvidenceId: e.EvidenceID}
	if e.AdmissionSource != "unknown" {
		v := wireSelection(e.Admitted)
		out.Admitted = &v
	}
	if e.ObservationSource != "unknown" {
		v := wireFacts(e.Observed)
		out.Observed = &v
	}
	return out
}

func wireSelection(s conversation.Selection) wire.BrowserSelection {
	return wire.BrowserSelection{Provider: s.Provider, Alias: s.Alias, AccountId: s.AccountID, ModelId: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorId: s.ConnectorID, ConnectorGrantId: s.ConnectorGrantID}
}

// wireFacts reports a fact without a source as unknown.
func wireFacts(v conversation.SelectionFacts) wire.BrowserSelectionFacts {
	fact := func(v conversation.ControlFact) wire.BrowserControlFact {
		if v.Source == "" {
			v.Source = "unknown"
		}
		return wire.BrowserControlFact{Source: v.Source, Value: v.Value, Literal: v.Literal}
	}
	return wire.BrowserSelectionFacts{Model: fact(v.Model), Effort: fact(v.Effort), Mode: fact(v.Mode), Connector: fact(v.Connector), ObservedAtMillis: desktop.Decimal(v.ObservedAtMillis)}
}
