package intent

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/transport/desktop"
)

func (a *Adapter) resolution() desktop.Method {
	// Concurrent: it waits for the effects gate, which a waiting promotion holds,
	// while the browser reply that ends the wait needs the pipe reader.
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatReadIntentResolve
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatReadIntentResolve", &in) != nil {
			return desktop.InvalidRequest()
		}
		v, err := a.Resolve(ctx, r.OperationID, in)
		return Outcome("ChatReadIntentResolved", v, err)
	}}
}

// Resolve resolves the preview's model from the host's configuration.
func (a *Adapter) Resolve(ctx context.Context, operation string, in wire.ChatReadIntentResolve) (*wire.ChatReadIntentResolved, error) {
	if a.owner == nil {
		return nil, unavailable()
	}
	// The replay digest is that of the whole request, so wire arrays keep their
	// order in it.
	raw, err := json.Marshal(in)
	requested := in.Requested
	out, resolveErr := a.owner.Resolve(ctx, intentsvc.ResolveCommand{
		OperationID: operation, Invalid: err != nil || invalid(operation, "ChatReadIntentResolve", in), Receipt: receipt(in.Admission),
		Digest:    sha256.Sum256(raw),
		Request:   peer.IntentRequest{Harness: requested.Harness, Model: requested.Model, Effort: requested.Effort, Mode: requested.Mode},
		Catalogue: func() (peer.IntentCatalogue, error) { return a.catalogue(in.Policy, in.Profiles) },
		Valid: func(c peer.IntentCapture) bool {
			return desktop.ValidateValue("ChatReadIntentResolved", resolved(in.Admission, c)) == nil
		},
	})
	if resolveErr != nil {
		return nil, resolveErr
	}
	v := resolved(in.Admission, out.Capture)
	return &v, nil
}

func resolved(admission wire.ChatComputerAdmissionResponse, c peer.IntentCapture) wire.ChatReadIntentResolved {
	r := c.Resolution
	return wire.ChatReadIntentResolved{Admission: admission, Selection: wireSelection(c.Selection),
		Resolution: wire.BrowserResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: wireSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationId: r.TranslationID},
		Required:   wire.BrowserRequiredControls{Model: c.Required.Model, Effort: c.Required.Effort, Mode: c.Required.Mode, Connector: c.Required.Connector}}
}

func wireSelection(s peer.IntentSelection) wire.BrowserSelection {
	return wire.BrowserSelection{Provider: s.Provider, Alias: s.Alias, AccountId: s.AccountID, ModelId: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorId: s.ConnectorID, ConnectorGrantId: s.ConnectorGrantID}
}

func portSelection(s wire.BrowserSelection) peer.IntentSelection {
	return peer.IntentSelection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountId, ModelID: s.ModelId, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorId, ConnectorGrantID: s.ConnectorGrantId}
}
