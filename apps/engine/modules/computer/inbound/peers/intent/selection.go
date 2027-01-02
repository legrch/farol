package intent

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// Selection is one model selection.
type Selection struct {
	Provider         string
	Alias            string
	AccountID        string
	ModelID          string
	Effort           string
	Mode             string
	ToolsEnabled     bool
	ConnectorID      string
	ConnectorGrantID string
}

// Resolution records how a requested selection was resolved.
type Resolution struct {
	RequestedAlias    string
	RequestedExecutor string
	RequestedEffort   string
	RequestedMode     string
	Resolved          Selection
	ConfigSHA256      string
	TranslationID     string
}

// Controls names the controls a selection requires.
type Controls struct {
	Model     bool
	Effort    bool
	Mode      bool
	Connector bool
}

// Capture is the one resolved selection of a preview.
type Capture struct {
	Selection  Selection
	Resolution Resolution
	Required   Controls
}

// ResolveRequest resolves the model of one preview. Digest is that of the whole
// request. Select is Chat's own resolver; it is called at most once, for the
// account the owner confirmed, and its error is the refusal's code.
type ResolveRequest struct {
	OperationID string
	Receipt     Receipt
	Digest      [32]byte
	Select      func(account string) (*Capture, error)
}

type ResolveResponse struct {
	Capture Capture
}

// Resolve captures one selection for the approved account before promotion.
func (c *Server) Resolve(ctx context.Context, request ResolveRequest) (*ResolveResponse, error) {
	if c == nil || c.owner == nil || request.Select == nil {
		return nil, errAbsent
	}
	resolver := c.owner.For(func() (peerport.IntentCatalogue, error) { return catalogue(request.Select), nil },
		func(intent.Capture) bool { return true })
	out, err := resolver.ResolveSelection(ctx, intentsvc.ResolveSelectionCommand{
		OperationID: request.OperationID,
		Receipt:     intent.Receipt(request.Receipt),
		Digest:      request.Digest,
	})
	if err != nil {
		return nil, classified(err)
	}
	return &ResolveResponse{Capture: published(out.Capture)}, nil
}

// catalogue is the caller's resolver in the service's terms.
type catalogue func(string) (*Capture, error)

func (c catalogue) Resolve(params peerport.ResolveParams) (*intent.Capture, error) {
	account := params.Account

	out, err := c(account)
	if err != nil {
		return nil, err
	}
	capture := captured(*out)
	return &capture, nil
}

func captured(c Capture) intent.Capture {
	r := c.Resolution
	return intent.Capture{
		Selection: intent.Selection(c.Selection),
		Required:  intent.Controls(c.Required),
		Resolution: intent.Resolution{
			RequestedAlias:    r.RequestedAlias,
			RequestedExecutor: r.RequestedExecutor,
			RequestedEffort:   r.RequestedEffort,
			RequestedMode:     r.RequestedMode,
			Resolved:          intent.Selection(r.Resolved),
			ConfigSHA256:      r.ConfigSHA256,
			TranslationID:     r.TranslationID,
		},
	}
}

func published(c intent.Capture) Capture {
	r := c.Resolution
	return Capture{
		Selection: Selection(c.Selection),
		Required:  Controls(c.Required),
		Resolution: Resolution{
			RequestedAlias:    r.RequestedAlias,
			RequestedExecutor: r.RequestedExecutor,
			RequestedEffort:   r.RequestedEffort,
			RequestedMode:     r.RequestedMode,
			Resolved:          Selection(r.Resolved),
			ConfigSHA256:      r.ConfigSHA256,
			TranslationID:     r.TranslationID,
		},
	}
}
