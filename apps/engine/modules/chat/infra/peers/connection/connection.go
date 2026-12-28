// Package connection adapts Computer's running connection to Chat's Connections
// port. It maps values only and keeps every error.
package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/connection"
)

// contract is the published Computer surface this peer uses. Tests supply a
// labelled double; production passes the actual *computer.Contract.
type contract interface {
	Current(context.Context, computer.CurrentRequest) (*computer.CurrentResponse, error)
}

type Peer struct{ computer contract }

var _ peer.Connections = (*Peer)(nil)

func New(owner *computer.Contract) *Peer { return &Peer{computer: owner} }

func (p *Peer) Current(ctx context.Context) (peer.Connection, error) {
	got, err := p.computer.Current(ctx, computer.CurrentRequest{})
	if err != nil {
		return peer.Connection{}, err
	}
	return peer.Connection{App: got.App, Runtime: got.RuntimeGeneration, Connector: got.ConnectorGeneration, Computer: got.ComputerGeneration}, nil
}
