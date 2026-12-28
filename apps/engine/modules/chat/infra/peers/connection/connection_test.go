package connection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/connection"
)

// answering is a labelled double of Computer's connection contract.
type answering struct {
	response *computer.CurrentResponse
	err      error
}

func (a answering) Current(context.Context, computer.CurrentRequest) (*computer.CurrentResponse, error) {
	return a.response, a.err
}

func TestThePeerMapsTheConnectionAndKeepsAnError(t *testing.T) {
	ctx := context.Background()
	p := &Peer{computer: answering{response: &computer.CurrentResponse{App: "app", RuntimeGeneration: "live", ConnectorGeneration: 2, ComputerGeneration: 3}}}
	if got, err := p.Current(ctx); err != nil || got != (peer.Connection{App: "app", Runtime: "live", Connector: 2, Computer: 3}) {
		t.Fatal(got, err)
	}
	refused := errors.New("refused")
	p = &Peer{computer: answering{err: refused}}
	if got, err := p.Current(ctx); err != refused || got != (peer.Connection{}) {
		t.Fatal(got, err)
	}
}
