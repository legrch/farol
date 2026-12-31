// Package fence adapts Computer's execution fence to Chat's ContextFences port:
// a summary-only phase is fenced in the process that records it, with no round
// trip over the desktop. It maps values only and keeps every error.
package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	Raise(context.Context, computer.RaiseRequest) (*computer.RaiseResponse, error)
	Lower(context.Context, computer.LowerRequest) (*computer.LowerResponse, error)
	Release(context.Context, computer.ReleaseRequest) (*computer.ReleaseResponse, error)
	Reconcile(context.Context, computer.ReconcileRequest) (*computer.ReconcileResponse, error)
	Standing(context.Context, computer.StandingRequest) (*computer.StandingResponse, error)
}

type Peer struct{ computer contract }

var _ client.ContextFences = (*Peer)(nil)

func New(owner *computer.Contract) *Peer {
	return &Peer{computer: owner}
}

func (p *Peer) Raise(ctx context.Context, operation, task string) error {
	_, err := p.computer.Raise(ctx, computer.RaiseRequest{Phase: computer.Phase{OperationID: operation, TaskID: task}})
	return err
}

func (p *Peer) Lower(ctx context.Context, operation string) error {
	_, err := p.computer.Lower(ctx, computer.LowerRequest{OperationID: operation})
	return err
}

func (p *Peer) Release(ctx context.Context, task string) error {
	_, err := p.computer.Release(ctx, computer.ReleaseRequest{TaskID: task})
	return err
}

func (p *Peer) Reconcile(ctx context.Context, open []client.FencedSummary) error {
	unresolved := make([]computer.Phase, len(open))
	for i, summary := range open {
		unresolved[i] = computer.Phase{OperationID: summary.OperationID, TaskID: summary.TaskID}
	}
	_, err := p.computer.Reconcile(ctx, computer.ReconcileRequest{Unresolved: unresolved})
	return err
}

func (p *Peer) Standing(ctx context.Context) (bool, error) {
	standing, err := p.computer.Standing(ctx, computer.StandingRequest{})
	if err != nil {
		return false, err
	}
	return standing.Recorded, nil
}
