// Package publication adapts Computer's published publication to Task: the
// current selection of one host and scratch, the exact read of the same visit,
// what it says to agents, the grants an agent works under and the origin of the
// publication. Only Retained remembers a read, for the owner's stop.
package publication

import (
	"context"
	"errors"

	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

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

// Origin names the profile, backend and owner of the publication as they are
// now. An absent publication has none.
func (p Publication) Origin() codex.ProfileOrigin {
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
func (p Publication) Names(ctx context.Context, hostID string, binding task.Binding) bool {
	if p.published == nil || ctx == nil || ctx.Err() != nil {
		return false
	}
	named := false
	err := p.published.WithCurrent(ctx, func(held publicationct.Current) error {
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

func readable(held publicationct.Current, selected bool) error {
	return task.Readable(task.Visit{Unknown: held.Unknown, Exhausted: held.Exhausted, Withdrawing: held.Withdrawing, Published: held.Published,
		Selected: selected, Fence: held.Fence, Revision: held.Revision})
}

// Current copies the selection and the exact read in ONE visit of the
// publication, then binds the selection to this read's host and scratch. The
// visit takes only the root's fence and state gates and performs no IO, clock
// callback, Task or Chat reentry or wait on the effects gate. Known identical
// metadata may be republished without replacing a retained Task client; a
// withdrawn or unknown root cannot.
func (p Publication) Current(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, *publication.Read, error) {
	return p.current(ctx, hostID, scratch, false)
}

func (p Publication) current(ctx context.Context, hostID, scratch string, includeJournal bool) (codexclient.AuthoritySnapshot, *publication.Read, error) {
	var snapshot, none codexclient.AuthoritySnapshot
	var read *publication.Read
	// An ended caller or a route that names no read visits nothing.
	if p.published == nil || p.valid == nil || ctx == nil || ctx.Err() != nil || !task.ReadRoute(p.valid, hostID, scratch) {
		return none, nil, task.ErrUnavailable
	}
	err := p.published.WithCurrent(ctx, func(held publicationct.Current) error {
		carried := Selected(held.Carried)
		selected := carried.Codex
		if includeJournal && carried.Journal != nil && carried.Journal.State == codexclient.AuthorityJournal {
			selected = carried.Journal
		}
		if err := readable(held, selected != nil); err != nil {
			return err
		}
		snapshot, read = *selected, copied(carried.Read)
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

// Published pairs the turn with the identity of the root it follows.
func (p Publication) Published(turn codexclient.PublishedTurn) (codex.ProfileOrigin, codexclient.PublishedTurn) {
	return p.Origin(), p.Turn(turn)
}

// Claim pairs a scratch-bound read with the same root that supplies its identity.
func (p Publication) Claim(read codexclient.ProfileRead) (codex.ProfileOrigin, codexclient.ProfileRead) {
	return p.Origin(), p.Read(read)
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
func reference(read *publication.Read) (controlct.Reference, error) {
	if read == nil {
		return controlct.Reference{}, task.ErrUnavailable
	}
	return controlct.Reference{ThreadID: read.ThreadID, TurnID: read.TurnID}, nil
}

// copied takes the exact pair out of the publication that retains it, so no
// caller keeps the publication's own pointer once its gates release. An absent
// pair stays absent.
func copied(read *publication.Read) *publication.Read {
	if read == nil {
		return nil
	}
	out := *read
	return &out
}
