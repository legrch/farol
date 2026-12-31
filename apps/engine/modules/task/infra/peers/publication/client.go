// Package publication adapts Computer's published publication to Task: the
// current selection of one host and scratch, what it says to agents, the grants
// an agent works under and the origin of the publication. Only Retained
// remembers a read, for the owner's stop.
package publication

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

// contract is Computer's published publication of one root. Its one value per
// root is comparable and names that root.
type contract interface {
	Identity(context.Context) (publication.Identity, bool)
	WithCurrent(context.Context, func(publication.Current) error) error
}

// Client is Task's view of one Computer publication. Every answer is read
// from the publication when asked.
type Client struct {
	published contract
	valid     func(string) bool
}

// New views published. Computer's contract of a missing root is nil and refuses
// every call, and so does no contract at all. valid is the identifier rule of a read's host.
func New(published contract, valid func(string) bool) Client {
	return Client{published: published, valid: valid}
}

// Origin names the profile, backend and owner of the publication as they are
// now. An absent publication has none.
func (p Client) Origin() codex.ProfileOrigin {
	if p.published == nil {
		return codex.ProfileOrigin{}
	}
	served, ok := p.published.Identity(context.Background())
	if !ok {
		return codex.ProfileOrigin{}
	}
	return codex.ProfileOrigin{ProfileID: served.ProfileID, BackendGeneration: served.BackendGeneration, OwnerID: served.OwnerID}
}

// Names reports that the publication as it is now selects this binding for the
// host. It takes no scratch directory, so it opens none.
func (p Client) Names(ctx context.Context, hostID string, binding task.Binding) bool {
	if p.published == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	named := false
	err := p.published.WithCurrent(ctx, func(held publication.Current) error {
		current := Selected(held.Carried).Codex
		if err := readable(held, current != nil); err != nil {
			return err
		}
		selected := current.Selection.Binding
		selected.HostID = hostID
		named = selected.Same(binding)
		return nil
	})
	return err == nil && named
}

func readable(held publication.Current, selected bool) error {
	return task.Readable(task.Visit{Unknown: held.Unknown, Exhausted: held.Exhausted, Withdrawing: held.Withdrawing, Published: held.Published,
		Selected: selected, Fence: held.Fence, Revision: held.Revision})
}

// Current copies the selection in ONE visit of the publication, then binds it to
// this read's host and scratch. The visit takes only the root's fence and state
// gates and performs no IO, clock callback, Task or Chat reentry or wait on the
// effects gate. Known identical metadata may be republished without replacing a
// retained Task client; a withdrawn or unknown root cannot.
func (p Client) Current(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, error) {
	var snapshot, none codexclient.AuthoritySnapshot
	// An ended caller or a route that names no read visits nothing.
	if p.published == nil || p.valid == nil || ctx == nil || ctx.Err() != nil || !task.ReadRoute(p.valid, hostID, scratch) {
		return none, domain.ErrUnavailable
	}
	err := p.published.WithCurrent(ctx, func(held publication.Current) error {
		carried := Selected(held.Carried)
		selected := carried.Codex
		if carried.Journal != nil && carried.Journal.State == codexclient.AuthorityJournal {
			selected = carried.Journal
		}
		if err := readable(held, selected != nil); err != nil {
			return err
		}
		snapshot = *selected
		return nil
	})
	if errors.Is(err, publication.ErrUnavailable) {
		err = domain.ErrUnavailable
	}
	if err != nil {
		return none, err
	}
	return snapshot.WithRoute(hostID, scratch), nil
}
