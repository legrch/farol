package intent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Resolve(ctx context.Context, operation string, receipt peer.ReadReceipt, digest [32]byte, choose func(string) (selection.Capture, error)) (selection.Capture, error) {
	out, err := p.computer.Resolve(ctx, intent.ResolveRequest{OperationID: operation, Receipt: intent.Receipt(receipt), Digest: digest,
		Select: func(account string) (*intent.Capture, error) {
			chosen, err := choose(account)
			if err != nil {
				return nil, err
			}
			capture := given(chosen)
			return &capture, nil
		}})
	if err != nil {
		return selection.Capture{}, err
	}
	return taken(out.Capture), nil
}

func taken(c intent.Capture) selection.Capture {
	r := c.Resolution
	return selection.Capture{Selection: selection.Selection(c.Selection), Required: selection.RequiredControls(c.Required),
		Resolution: selection.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode,
			Resolved: selection.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}}
}
