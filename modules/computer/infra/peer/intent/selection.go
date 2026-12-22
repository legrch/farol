package intent

import (
	"github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/computer/app/port"
)

// Catalogue maps one Chat model catalogue, passing a refused one through.
func Catalogue(c *conversation.ModelCatalogue, err error) (port.IntentCatalogue, error) {
	if err != nil {
		return nil, err
	}
	return catalogue{c: c}, nil
}

type catalogue struct{ c *conversation.ModelCatalogue }

// Resolve maps the request and its capture field for field.
func (m catalogue) Resolve(requested port.IntentRequest, account string) (*port.IntentCapture, error) {
	out, err := m.c.Resolve(conversation.ModelRequest{Harness: requested.Harness, Model: requested.Model, Effort: requested.Effort, RequestedMode: requested.Mode}, account)
	if err != nil {
		return nil, err
	}
	r := out.Resolution
	return &port.IntentCapture{Selection: portSelection(out.Selection),
		Resolution: port.IntentResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: portSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID},
		Required:   port.IntentControls{Model: out.Required.Model, Effort: out.Required.Effort, Mode: out.Required.Mode, Connector: out.Required.Connector}}, nil
}

func selection(s port.IntentSelection) conversation.Selection {
	return conversation.Selection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountID, ModelID: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorID, ConnectorGrantID: s.ConnectorGrantID}
}

func portSelection(s conversation.Selection) port.IntentSelection {
	return port.IntentSelection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountID, ModelID: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorID, ConnectorGrantID: s.ConnectorGrantID}
}

func resolution(r port.IntentResolution) conversation.ModelResolution {
	return conversation.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}
}
