// Package intent adapts Computer's published read intents to Chat's ReadIntents
// port: the read-only task admits, reads, approves, promotes and withdraws in
// process, with no round trip over the desktop. It maps values only.
package intent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	Admit(context.Context, intent.AdmitRequest) (*intent.AdmitResponse, error)
	Approve(context.Context, intent.ApproveRequest) (*intent.ApproveResponse, error)
	Resolve(context.Context, intent.ResolveRequest) (*intent.ResolveResponse, error)
	Promote(context.Context, intent.PromoteRequest) (*intent.PromoteResponse, error)
	Withdraw(context.Context, intent.WithdrawRequest) (*intent.WithdrawResponse, error)
}

// Read reads one file over the route that the admission installed.
type Read func(context.Context, workspace.ReadRequest) (*workspace.ReadResponse, error)

// Client is Chat's read intents over the Computer contract.
type Client struct {
	computer contract
	read     Read
	newID    func() (string, error)
}

var _ peer.ReadIntents = (*Client)(nil)

// New adapts the contract. read must check the installed route's own fence.
func New(owner contract, fetched Read, newID func() (string, error)) *Client {
	return &Client{computer: owner, read: fetched, newID: newID}
}

func given(c selection.Capture) intent.Capture {
	r := c.Resolution
	return intent.Capture{Selection: intent.Selection(c.Selection), Required: intent.Controls(c.Required),
		Resolution: intent.Resolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode,
			Resolved: intent.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}}
}
