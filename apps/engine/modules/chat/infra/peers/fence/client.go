// Package fence adapts Computer's execution fence to Chat's ContextFences port:
// a summary-only phase is fenced in the process that records it, with no round
// trip over the desktop. It maps values only and keeps every error.
package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	Raise(context.Context, fence.RaiseRequest) (*fence.RaiseResponse, error)
	Lower(context.Context, fence.LowerRequest) (*fence.LowerResponse, error)
	Release(context.Context, fence.ReleaseRequest) (*fence.ReleaseResponse, error)
	Reconcile(context.Context, fence.ReconcileRequest) (*fence.ReconcileResponse, error)
	Standing(context.Context, fence.StandingRequest) (*fence.StandingResponse, error)
}

type Client struct{ computer contract }

var _ client.ContextFences = (*Client)(nil)

func New(owner *fence.Server) *Client {
	return &Client{computer: owner}
}
