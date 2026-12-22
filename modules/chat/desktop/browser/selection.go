package browser

import (
	wire "github.com/legrch/farol/gen/desktop/v1"
	port "github.com/legrch/farol/modules/chat/app/port/browser"
	"github.com/legrch/farol/transport/desktop"
)

func toSelection(v port.Selection) wire.BrowserSelection {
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

func fromSelection(v wire.BrowserSelection) port.Selection {
	return port.Selection{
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

func toResolution(v port.Resolution) wire.BrowserResolution {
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

func toTarget(v port.Target) wire.BrowserTarget {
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

func toRequired(v port.RequiredControls) wire.BrowserRequiredControls {
	return wire.BrowserRequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}

func fromRequired(v wire.BrowserRequiredControls) port.RequiredControls {
	return port.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}

func toFact(v port.ControlFact) wire.BrowserControlFact {
	if v.Source == "" {
		v.Source = "unknown"
	}
	return wire.BrowserControlFact{Source: v.Source, Value: v.Value, Literal: v.Literal}
}

func fromFact(v wire.BrowserControlFact) port.ControlFact {
	return port.ControlFact{Source: v.Source, Value: v.Value, Literal: v.Literal}
}

func toFacts(v port.SelectionFacts) wire.BrowserSelectionFacts {
	return wire.BrowserSelectionFacts{Model: toFact(v.Model), Effort: toFact(v.Effort), Mode: toFact(v.Mode), Connector: toFact(v.Connector), ObservedAtMillis: desktop.Decimal(v.ObservedAtMillis)}
}

func fromFacts(v wire.BrowserSelectionFacts) port.SelectionFacts {
	return port.SelectionFacts{Model: fromFact(v.Model), Effort: fromFact(v.Effort), Mode: fromFact(v.Mode), Connector: fromFact(v.Connector), ObservedAtMillis: desktop.Uint(v.ObservedAtMillis)}
}
