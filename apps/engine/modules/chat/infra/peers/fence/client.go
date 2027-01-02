// Package fence adapts Computer's execution fence to Chat's ContextFences port:
// a summary-only phase is fenced in the process that records it, with no round
// trip over the desktop. It maps values only and keeps every error.
package fence

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	Raise(context.Context, fencepeer.RaiseRequest) (*fencepeer.RaiseResponse, error)
	Lower(context.Context, fencepeer.LowerRequest) (*fencepeer.LowerResponse, error)
	Release(context.Context, fencepeer.ReleaseRequest) (*fencepeer.ReleaseResponse, error)
	Reconcile(context.Context, fencepeer.ReconcileRequest) (*fencepeer.ReconcileResponse, error)
	Standing(context.Context, fencepeer.StandingRequest) (*fencepeer.StandingResponse, error)
}

type Client struct {
	computer contract
}

var _ clientport.ContextFences = (*Client)(nil)

func New(owner *fencepeer.Server) *Client {
	return &Client{computer: owner}
}
