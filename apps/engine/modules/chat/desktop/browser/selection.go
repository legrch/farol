package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func toSelection(v bridge.Selection) wire.BrowserSelection {
	return wire.BrowserSelection{
		Provider:         v.Provider,
		Alias:            v.Alias,
		AccountId:        v.AccountID,
		ModelId:          v.ModelID,
		Effort:           v.Effort,
		Mode:             v.Mode,
		ToolsEnabled:     v.ToolsEnabled,
		ConnectorId:      v.ConnectorID,
		ConnectorGrantId: v.ConnectorGrantID,
	}
}

func fromSelection(v wire.BrowserSelection) bridge.Selection {
	return bridge.Selection{
		Provider:         v.Provider,
		Alias:            v.Alias,
		AccountID:        v.AccountId,
		ModelID:          v.ModelId,
		Effort:           v.Effort,
		Mode:             v.Mode,
		ToolsEnabled:     v.ToolsEnabled,
		ConnectorID:      v.ConnectorId,
		ConnectorGrantID: v.ConnectorGrantId,
	}
}

func toResolution(v bridge.Resolution) wire.BrowserResolution {
	return wire.BrowserResolution{
		RequestedAlias:    v.RequestedAlias,
		RequestedExecutor: v.RequestedExecutor,
		RequestedEffort:   v.RequestedEffort,
		RequestedMode:     v.RequestedMode,
		ConfigSHA256:      v.ConfigSHA256,
		TranslationId:     v.TranslationID,
		Resolved:          toSelection(v.Resolved),
	}
}

func toTarget(v bridge.Target) wire.BrowserTarget {
	return wire.BrowserTarget{
		Required:           toRequired(v.Required),
		Mode:               v.Mode,
		ConversationId:     v.ConversationID,
		PreviousUserTurnId: v.PreviousUserTurnID,
		PreviousReplyId:    v.PreviousReplyID,
		Selection:          toSelection(v.Selection),
		Resolution:         toResolution(v.Resolution),
	}
}

func toRequired(v bridge.RequiredControls) wire.BrowserRequiredControls {
	return wire.BrowserRequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}

func fromRequired(v wire.BrowserRequiredControls) bridge.RequiredControls {
	return bridge.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}

func toFact(v bridge.ControlFact) wire.BrowserControlFact {
	if v.Source == "" {
		v.Source = "unknown"
	}
	return wire.BrowserControlFact{Source: v.Source, Value: v.Value, Literal: v.Literal}
}

func fromFact(v wire.BrowserControlFact) bridge.ControlFact {
	return bridge.ControlFact{Source: v.Source, Value: v.Value, Literal: v.Literal}
}

func toFacts(v bridge.SelectionFacts) wire.BrowserSelectionFacts {
	return wire.BrowserSelectionFacts{Model: toFact(v.Model), Effort: toFact(v.Effort), Mode: toFact(v.Mode), Connector: toFact(v.Connector), ObservedAtMillis: desktop.Decimal(v.ObservedAtMillis)}
}

func fromFacts(v wire.BrowserSelectionFacts) bridge.SelectionFacts {
	return bridge.SelectionFacts{Model: fromFact(v.Model), Effort: fromFact(v.Effort), Mode: fromFact(v.Mode), Connector: fromFact(v.Connector), ObservedAtMillis: desktop.Uint(v.ObservedAtMillis)}
}
