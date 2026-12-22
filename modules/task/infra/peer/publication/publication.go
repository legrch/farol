// Package publication adapts Computer's published publication to Task: the
// current selection of one host and scratch, the exact read of the same visit,
// and whether the publication belongs to a Task backend. It keeps none of them.
package publication

import (
	"context"
	"errors"

	publicationct "github.com/legrch/farol/modules/computer/contracts/publication"
	"github.com/legrch/farol/modules/task/app/ports/peer"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
)

// Backend is the backend context and owner one Task lifetime was opened for.
type Backend struct {
	ProfileID, BackendGeneration, OwnerID string
}

// contract is Computer's published publication of one root. Its one value per
// root is comparable and names that root.
type contract interface {
	Identity(context.Context) (publicationct.Identity, bool)
	WithCurrent(context.Context, func(publicationct.Current) error) error
}

// Publication is Task's view of one Computer publication. Every answer is read
// from the publication when asked.
type Publication struct {
	published contract
	valid     func(string) bool
}

// New views published. Computer's contract of a missing root is nil and refuses
// every call, and so does no contract at all. valid is the identifier rule of a read's host.
func New(published contract, valid func(string) bool) Publication {
	return Publication{published: published, valid: valid}
}

// Belongs reports that the publication is of this backend and owner, comparing
// both identities as they are now.
func (p Publication) Belongs(backend *Backend) bool {
	if p.published == nil {
		return false
	}
	served, ok := p.published.Identity(context.Background())
	return ok && backend != nil && served == publicationct.Identity{ProfileID: backend.ProfileID, BackendGeneration: backend.BackendGeneration, OwnerID: backend.OwnerID}
}

// Current copies the selection and the exact read in ONE visit of the
// publication, then binds the selection to this read's host and scratch. The
// visit takes only the root's fence and state gates and performs no IO, clock
// callback, Task or Chat reentry or wait on the effects gate. Known identical
// metadata may be republished without replacing a retained Task client; a
// withdrawn or unknown root cannot.
func (p Publication) Current(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, *peer.TaskPublicationRead, error) {
	var snapshot, none codexclient.AuthoritySnapshot
	var read *peer.TaskPublicationRead
	// An ended caller or a route that names no read visits nothing.
	if p.published == nil || p.valid == nil || ctx == nil || ctx.Err() != nil || !task.ReadRoute(p.valid, hostID, scratch) {
		return none, nil, task.ErrUnavailable
	}
	err := p.published.WithCurrent(ctx, func(held publicationct.Current) error {
		carried := Selected(held.Carried)
		if err := task.Readable(task.Visit{Unknown: held.Unknown, Exhausted: held.Exhausted, Published: held.Published,
			Selected: carried.Codex != nil, Fence: held.Fence, Revision: held.Revision}); err != nil {
			return err
		}
		snapshot, read = *carried.Codex, copied(carried.Read)
		return nil
	})
	if errors.Is(err, publicationct.ErrUnavailable) {
		err = task.ErrUnavailable
	}
	if err != nil {
		return none, nil, err
	}
	return snapshot.WithRoute(hostID, scratch), read, nil
}

// Authority is the current selection and the exact read it names, both of one
// visit. This metadata proves no native or provider membership or authority and
// activates no external read route.
func (p Publication) Authority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, controlct.Reference, error) {
	snapshot, read, err := p.Current(ctx, hostID, scratch)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	ref, err := reference(read)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	return snapshot, ref, nil
}

// Turn makes a turn follow this publication.
func (p Publication) Turn(turn codexclient.PublishedTurn) codexclient.PublishedTurn {
	turn.Current = func(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, error) {
		snapshot, _, err := p.Current(ctx, hostID, scratch)
		return snapshot, err
	}
	return turn
}

// Read makes a selected read over this publication. Its source is the root's one
// contract, which is what a lifetime's one read is claimed over. The publication
// is a prerequisite, not native qualification.
func (p Publication) Read(read codexclient.ProfileRead) codexclient.ProfileRead {
	read.Source, read.Current = p.published, p.Authority
	return read
}

// reference names the exact pair a current publication carries. A publication
// without one has no exact read.
func reference(read *peer.TaskPublicationRead) (controlct.Reference, error) {
	if read == nil {
		return controlct.Reference{}, task.ErrUnavailable
	}
	return controlct.Reference{ThreadID: read.ThreadID, TurnID: read.TurnID}, nil
}

// copied takes the exact pair out of the publication that retains it, so no
// caller keeps the publication's own pointer once its gates release. An absent
// pair stays absent.
func copied(read *peer.TaskPublicationRead) *peer.TaskPublicationRead {
	if read == nil {
		return nil
	}
	out := *read
	return &out
}
