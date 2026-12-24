package turn

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Selection maps a wire selection into the Chat contract.
func Selection(s wire.BrowserSelection) conversation.Selection {
	return conversation.Selection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountId, ModelID: s.ModelId, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorId, ConnectorGrantID: s.ConnectorGrantId}
}

// Resolution maps a wire model resolution into the Chat contract.
func Resolution(s wire.BrowserResolution) conversation.ModelResolution {
	return conversation.ModelResolution{RequestedAlias: s.RequestedAlias, RequestedExecutor: s.RequestedExecutor, RequestedEffort: s.RequestedEffort, RequestedMode: s.RequestedMode, Resolved: Selection(s.Resolved), ConfigSHA256: s.ConfigSHA256, TranslationID: s.TranslationId}
}

// WireCapture renders the captured selection of a start.
func WireCapture(capture client.ModelSelectionCapture) (wire.BrowserSelection, wire.BrowserResolution, wire.BrowserRequiredControls) {
	selection := capture.Selection
	resolved := wire.BrowserSelection{Provider: selection.Provider, Alias: selection.Alias, AccountId: selection.AccountID, ModelId: selection.ModelID, Effort: selection.Effort, Mode: selection.Mode, ToolsEnabled: selection.ToolsEnabled, ConnectorId: selection.ConnectorID, ConnectorGrantId: selection.ConnectorGrantID}
	r := capture.Resolution
	resolution := wire.BrowserResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: resolved, ConfigSHA256: r.ConfigSHA256, TranslationId: r.TranslationID}
	required := wire.BrowserRequiredControls{Model: capture.Required.Model, Effort: capture.Required.Effort, Mode: capture.Required.Mode, Connector: capture.Required.Connector}
	return resolved, resolution, required
}
