package snapshot

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

type contract interface {
	WithCurrent(context.Context, func(publication.Current) error) error
}

// Client reads one route under the publication fence.
type Client struct {
	published   contract
	valid       func(string) bool
	selectRoute func(publication.Current) (*codex.AuthoritySnapshot, error)
}

func New(published contract, valid func(string) bool, selectRoute func(publication.Current) (*codex.AuthoritySnapshot, error)) Client {
	return Client{published: published, valid: valid, selectRoute: selectRoute}
}
