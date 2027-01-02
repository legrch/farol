package snapshot

import (
	"context"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

type contract interface {
	WithCurrent(context.Context, func(publicationpeer.Current) error) error
}

// Client reads one route under the publication fence.
type Client struct {
	published   contract
	valid       func(string) bool
	selectRoute func(publicationpeer.Current) (*selectionclient.AuthoritySnapshot, error)
}

func New(published contract, valid func(string) bool, selectRoute func(publicationpeer.Current) (*selectionclient.AuthoritySnapshot, error)) Client {
	return Client{
		published:   published,
		valid:       valid,
		selectRoute: selectRoute,
	}
}
