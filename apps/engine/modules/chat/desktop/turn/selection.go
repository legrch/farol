package turn

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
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

func wireSelection(s selection.Selection) wire.BrowserSelection {
	return wire.BrowserSelection{Provider: s.Provider, Alias: s.Alias, AccountId: s.AccountID, ModelId: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorId: s.ConnectorID, ConnectorGrantId: s.ConnectorGrantID}
}

// WireCapture renders the captured selection of a start.
func WireCapture(capture client.ModelSelectionCapture) (wire.BrowserSelection, wire.BrowserResolution, wire.BrowserRequiredControls) {
	resolved := wireSelection(capture.Selection)
	r := capture.Resolution
	resolution := wire.BrowserResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: resolved, ConfigSHA256: r.ConfigSHA256, TranslationId: r.TranslationID}
	required := wire.BrowserRequiredControls{Model: capture.Required.Model, Effort: capture.Required.Effort, Mode: capture.Required.Mode, Connector: capture.Required.Connector}
	return resolved, resolution, required
}
