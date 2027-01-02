// Package publication adapts Computer's published publication to Task: the
// current selection of one host and scratch, what it says to agents, the grants
// an agent works under and the origin of the publication. Only Retained
// remembers a read, for the owner's stop.
package publication

import (
	"context"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	snapshotpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/snapshot"
)

type reader = snapshotpeer.Client

// contract is Computer's published publication of one root. Its one value per
// root is comparable and names that root.
type contract interface {
	Identity(context.Context) (publicationpeer.Identity, bool)
	WithCurrent(context.Context, func(publicationpeer.Current) error) error
}

// Client is Task's view of one Computer publication. Every answer is read
// from the publication when asked.
type Client struct {
	published contract
	reader
}

// New views published. Computer's contract of a missing root is nil and refuses
// every call, and so does no contract at all. valid is the identifier rule of a read's host.
func New(published contract, valid func(string) bool) Client {
	return Client{
		published: published,
		reader:    snapshotpeer.New(published, valid, selectedRoute),
	}
}

func readable(held publicationpeer.Current, selected bool) error {
	return task.Readable(task.Visit{
		Unknown:     held.Unknown,
		Exhausted:   held.Exhausted,
		Withdrawing: held.Withdrawing,
		Published:   held.Published,
		Selected:    selected,
		Fence:       held.Fence,
		Revision:    held.Revision,
	})
}

func selectedRoute(held publicationpeer.Current) (*selectionclient.AuthoritySnapshot, error) {
	carried := Selected(held.Carried)
	selected := carried.Codex
	if carried.Journal != nil && carried.Journal.State == selectionclient.AuthorityJournal {
		selected = carried.Journal
	}
	if err := readable(held, selected != nil); err != nil {
		return nil, err
	}
	return selected, nil
}
