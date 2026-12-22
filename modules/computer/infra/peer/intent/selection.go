package intent

import (
	"github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
)

// Catalogue maps one Chat model catalogue, passing a refused one through.
func Catalogue(c *conversation.ModelCatalogue, err error) (peer.IntentCatalogue, error) {
	if err != nil {
		return nil, err
	}
	return catalogue{c: c}, nil
}

type catalogue struct{ c *conversation.ModelCatalogue }

// Resolve maps the request and its capture field for field.
func (m catalogue) Resolve(requested peer.IntentRequest, account string) (*peer.IntentCapture, error) {
	out, err := m.c.Resolve(conversation.ModelRequest{Harness: requested.Harness, Model: requested.Model, Effort: requested.Effort, RequestedMode: requested.Mode}, account)
	if err != nil {
		return nil, err
	}
	r := out.Resolution
	return &peer.IntentCapture{Selection: portSelection(out.Selection),
		Resolution: peer.IntentResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: portSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID},
		Required:   peer.IntentControls{Model: out.Required.Model, Effort: out.Required.Effort, Mode: out.Required.Mode, Connector: out.Required.Connector}}, nil
}

func selection(s peer.IntentSelection) conversation.Selection {
	return conversation.Selection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountID, ModelID: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorID, ConnectorGrantID: s.ConnectorGrantID}
}

func portSelection(s conversation.Selection) peer.IntentSelection {
	return peer.IntentSelection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountID, ModelID: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorID, ConnectorGrantID: s.ConnectorGrantID}
}

func resolution(r peer.IntentResolution) conversation.ModelResolution {
	return conversation.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}
}
