package turn

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
)

// handle is a turn in the contract.
func handle(id string, b turn.TurnBinding) *chatv1.TurnHandle {
	return &chatv1.TurnHandle{
		HandleId: id,
		Binding:  Binding(b),
	}
}

// Binding is the identity of a turn in the contract.
func Binding(b turn.TurnBinding) *chatv1.TurnBinding {
	return &chatv1.TurnBinding{
		ProfileId:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerId:           b.OwnerID,
		SessionId:         b.SessionID,
		TaskId:            b.TaskID,
		TaskEpoch:         b.TaskEpoch,
		ParticipantId:     b.ParticipantID,
		TurnId:            b.TurnID,
		OperationId:       b.OperationID,
		TurnGeneration:    b.TurnGeneration,
	}
}

// chosen maps a selection of the contract.
func chosen(s *chatv1.TurnSelection) selection.Selection {
	return selection.Selection{
		Provider:         s.GetProvider(),
		Alias:            s.GetAlias(),
		AccountID:        s.GetAccountId(),
		ModelID:          s.GetModelId(),
		Effort:           s.GetEffort(),
		Mode:             s.GetMode(),
		ToolsEnabled:     s.GetToolsEnabled(),
		ConnectorID:      s.GetConnectorId(),
		ConnectorGrantID: s.GetConnectorGrantId(),
	}
}

func selected(s selection.Selection) *chatv1.TurnSelection {
	return &chatv1.TurnSelection{
		Provider:         s.Provider,
		Alias:            s.Alias,
		AccountId:        s.AccountID,
		ModelId:          s.ModelID,
		Effort:           s.Effort,
		Mode:             s.Mode,
		ToolsEnabled:     s.ToolsEnabled,
		ConnectorId:      s.ConnectorID,
		ConnectorGrantId: s.ConnectorGrantID,
	}
}

// resolution maps a model resolution of the contract.
func resolution(s *chatv1.TurnResolution) selection.ModelResolution {
	return selection.ModelResolution{
		RequestedAlias:    s.GetRequestedAlias(),
		RequestedExecutor: s.GetRequestedExecutor(),
		RequestedEffort:   s.GetRequestedEffort(),
		RequestedMode:     s.GetRequestedMode(),
		Resolved:          chosen(s.GetResolved()),
		ConfigSHA256:      s.GetConfigSha256(),
		TranslationID:     s.GetTranslationId(),
	}
}

func resolved(r selection.ModelResolution) *chatv1.TurnResolution {
	return &chatv1.TurnResolution{
		RequestedAlias:    r.RequestedAlias,
		RequestedExecutor: r.RequestedExecutor,
		RequestedEffort:   r.RequestedEffort,
		RequestedMode:     r.RequestedMode,
		Resolved:          selected(r.Resolved),
		ConfigSha256:      r.ConfigSHA256,
		TranslationId:     r.TranslationID,
	}
}

func controls(c *chatv1.TurnControls) selection.RequiredControls {
	return selection.RequiredControls{
		Model:     c.GetModel(),
		Effort:    c.GetEffort(),
		Mode:      c.GetMode(),
		Connector: c.GetConnector(),
	}
}

func controlled(c selection.RequiredControls) *chatv1.TurnControls {
	return &chatv1.TurnControls{
		Model:     c.Model,
		Effort:    c.Effort,
		Mode:      c.Mode,
		Connector: c.Connector,
	}
}

// Evidence omits the admitted selection and the observed facts when their source
// is unknown: an unknown source carries no claim to render.
func Evidence(e selection.Evidence) *chatv1.TurnEvidence {
	out := &chatv1.TurnEvidence{
		PinnedSource:      e.PinnedSource,
		Requested:         selected(e.Requested),
		Resolution:        resolved(e.Resolution),
		ResolutionSource:  e.ResolutionSource,
		AdmissionSource:   e.AdmissionSource,
		ObservationSource: e.ObservationSource,
		EvidenceId:        e.EvidenceID,
	}
	if e.AdmissionSource != "unknown" {
		out.Admitted = selected(e.Admitted)
	}
	if e.ObservationSource != "unknown" {
		v := e.Observed
		out.Observed = &chatv1.TurnFacts{
			Model:            fact(v.Model),
			Effort:           fact(v.Effort),
			Mode:             fact(v.Mode),
			Connector:        fact(v.Connector),
			ObservedAtMillis: v.ObservedAtMillis,
		}
	}
	return out
}

// fact reports a fact without a source as unknown.
func fact(v selection.ControlFact) *chatv1.TurnFact {
	if v.Source == "" {
		v.Source = "unknown"
	}
	return &chatv1.TurnFact{
		Source:  string(v.Source),
		Value:   v.Value,
		Literal: v.Literal,
	}
}
