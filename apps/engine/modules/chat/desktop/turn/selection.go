package turn

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// chosen maps a wire selection.
func chosen(s wire.BrowserSelection) selection.Selection {
	return selection.Selection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountId, ModelID: s.ModelId, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorId, ConnectorGrantID: s.ConnectorGrantId}
}

// resolution maps a wire model resolution.
func resolution(s wire.BrowserResolution) selection.ModelResolution {
	return selection.ModelResolution{RequestedAlias: s.RequestedAlias, RequestedExecutor: s.RequestedExecutor, RequestedEffort: s.RequestedEffort, RequestedMode: s.RequestedMode, Resolved: chosen(s.Resolved), ConfigSHA256: s.ConfigSHA256, TranslationID: s.TranslationId}
}

func controls(c wire.BrowserRequiredControls) selection.RequiredControls {
	return selection.RequiredControls{Model: c.Model, Effort: c.Effort, Mode: c.Mode, Connector: c.Connector}
}
