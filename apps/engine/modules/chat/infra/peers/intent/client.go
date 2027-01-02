// Package intent adapts Computer's published read intents to Chat's ReadIntents
// port: the read-only task admits, reads, approves, promotes and withdraws in
// process, with no round trip over the desktop. It maps values only.
package intent

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	workspacepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	Admit(context.Context, intentpeer.AdmitRequest) (*intentpeer.AdmitResponse, error)
	Approve(context.Context, intentpeer.ApproveRequest) (*intentpeer.ApproveResponse, error)
	Resolve(context.Context, intentpeer.ResolveRequest) (*intentpeer.ResolveResponse, error)
	Promote(context.Context, intentpeer.PromoteRequest) (*intentpeer.PromoteResponse, error)
	Withdraw(context.Context, intentpeer.WithdrawRequest) (*intentpeer.WithdrawResponse, error)
}

// Read reads one file over the route that the admission installed.
type Read func(context.Context, workspacepeer.ReadRequest) (*workspacepeer.ReadResponse, error)

// Client is Chat's read intents over the Computer contract.
type Client struct {
	computer contract
	read     Read
	newID    func() (string, error)
}

var _ peerport.ReadIntents = (*Client)(nil)

// New adapts the contract. read must check the installed route's own fence.
func New(owner contract, fetched Read, newID func() (string, error)) *Client {
	return &Client{
		computer: owner,
		read:     fetched,
		newID:    newID,
	}
}

func given(c selection.Capture) intentpeer.Capture {
	r := c.Resolution
	return intentpeer.Capture{
		Selection: intentpeer.Selection(c.Selection),
		Required:  intentpeer.Controls(c.Required),
		Resolution: intentpeer.Resolution{
			RequestedAlias:    r.RequestedAlias,
			RequestedExecutor: r.RequestedExecutor,
			RequestedEffort:   r.RequestedEffort,
			RequestedMode:     r.RequestedMode,
			Resolved:          intentpeer.Selection(r.Resolved),
			ConfigSHA256:      r.ConfigSHA256,
			TranslationID:     r.TranslationID,
		},
	}
}
