package exchange

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func toSelection(v selection.Selection) wire.BrowserSelection {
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

func fromSelection(v wire.BrowserSelection) selection.Selection {
	return selection.Selection{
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

func toResolution(v selection.ModelResolution) wire.BrowserResolution {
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

func toTarget(v conversation.Target) wire.BrowserTarget {
	return wire.BrowserTarget{
		Required:           toRequired(v.Required),
		Mode:               string(v.Mode),
		ConversationId:     v.ConversationID,
		PreviousUserTurnId: v.PreviousUserTurnID,
		PreviousReplyId:    v.PreviousReplyID,
		Selection:          toSelection(v.Selection),
		Resolution:         toResolution(v.Resolution),
	}
}

func toRequired(v selection.RequiredControls) wire.BrowserRequiredControls {
	return wire.BrowserRequiredControls{
		Model:     v.Model,
		Effort:    v.Effort,
		Mode:      v.Mode,
		Connector: v.Connector,
	}
}

func fromRequired(v wire.BrowserRequiredControls) selection.RequiredControls {
	return selection.RequiredControls{
		Model:     v.Model,
		Effort:    v.Effort,
		Mode:      v.Mode,
		Connector: v.Connector,
	}
}

func toFact(v selection.ControlFact) wire.BrowserControlFact {
	if v.Source == "" {
		v.Source = selection.FactUnknown
	}
	return wire.BrowserControlFact{
		Source:  string(v.Source),
		Value:   v.Value,
		Literal: v.Literal,
	}
}

func fromFact(v wire.BrowserControlFact) selection.ControlFact {
	return selection.ControlFact{
		Source:  selection.FactSource(v.Source),
		Value:   v.Value,
		Literal: v.Literal,
	}
}

func toFacts(v selection.Facts) wire.BrowserSelectionFacts {
	return wire.BrowserSelectionFacts{
		Model:            toFact(v.Model),
		Effort:           toFact(v.Effort),
		Mode:             toFact(v.Mode),
		Connector:        toFact(v.Connector),
		ObservedAtMillis: strconv.FormatUint(v.ObservedAtMillis, 10),
	}
}

func fromFacts(v wire.BrowserSelectionFacts) selection.Facts {
	return selection.Facts{
		Model:            fromFact(v.Model),
		Effort:           fromFact(v.Effort),
		Mode:             fromFact(v.Mode),
		Connector:        fromFact(v.Connector),
		ObservedAtMillis: number(v.ObservedAtMillis),
	}
}
