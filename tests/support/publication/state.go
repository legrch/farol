// Package publication reaches and reads the states of a root through its
// public operations.
package publication

import (
	"context"
	"strconv"

	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

// State is one root as its public operations show it and move it.
type State struct {
	root *publicationcap.Capability
}

func Of(root *publicationcap.Capability) State {
	return State{root: root}
}

// current is the root's state as a currentness check reads it, under the fence
// and state gates: a caller of Revision, Active, Exhausted or Known holds
// neither.
func (s State) current() (state publication.Current) {
	_ = s.root.WithCurrent(context.Background(), func(held publication.Current) error {
		state = held
		return nil
	})
	return state
}

func (s State) Revision() uint64 { return s.current().Revision }
func (s State) Active() bool     { return s.current().Active }
func (s State) Exhausted() bool  { return s.current().Exhausted }

// Known is a copy of the live record, nil without one. The selection it
// carries is the record's own.
func (s State) Known() *publication.Known { return s.current().Known }

func (s State) Unknown() bool              { return s.root.Unknown() }
func (s State) Retiring() bool             { return s.root.Retiring() }
func (s State) Inactive(fence uint64) bool { return s.root.Inactive(fence) }
func (s State) Activate(fence uint64) error {
	return s.root.Commit(capabilityport.CommitParams{
		Fence:    fence,
		Activate: true,
		Install:  nil,
	})
}

func (s State) Withdraw() (uint64, error) { return s.root.Withdraw() }

// Cross makes the root unknown, as a known effect that crossed a withdrawal
// does: nothing is installed and the fence does not move.
func (s State) Cross() {
	_ = s.root.Commit(capabilityport.CommitParams{
		Fence:    0,
		Activate: false,
		Install:  nil,
	})
}

// acknowledging is a Store that takes one publication and keeps nothing: it
// answers the revision after the one written, so the Store under it stays as
// the suite left it.
type acknowledging struct {
	accessrepo.Held
	revision   uint64
	generation uint64
}

func (s *acknowledging) UpdateApproval(_ context.Context, p repoport.ApprovalParams) error {
	s.revision, s.generation = p.Revision+1, p.Approval.Generation
	return nil
}

func (s *acknowledging) Status(context.Context) (accessrepo.Status, error) {
	return accessrepo.Status{
		Revision:        s.revision,
		Generation:      s.generation,
		ApprovalPresent: true,
	}, nil
}

// Publish publishes at a fresh fence of root the approval and the selection of
// record, with the Store revision, the Settings revision and the operation that
// record's receipt names, as production publishes it. store is the Store the
// root asks; it is replaced for this one call, so nothing else may ask it
// meanwhile. The answer is the acknowledged receipt.
func (s State) Publish(store *accessrepo.Held, record publication.Known) (identity.Publication, error) {
	written, err := strconv.ParseUint(record.Publication.StoreRevision, 10, 64)
	if err != nil {
		return identity.Publication{}, err
	}
	fence, err := s.root.Withdraw()
	if err != nil {
		return identity.Publication{}, err
	}
	saved := *store
	*store = &acknowledging{Held: saved}
	defer func() { *store = saved }()
	return s.root.Publish(context.Background(), capabilityport.DocumentPublishParams{
		Operation: record.Publication.PublishOperationID,
		Prepare: func(context.Context) (*publication.Prepared, error) {
			return &publication.Prepared{
				Approval:         record.Approval,
				Task:             record.Task,
				Fence:            strconv.FormatUint(fence, 10),
				ExpectedRevision: strconv.FormatUint(written-1, 10),
				SettingsRevision: record.Publication.SettingsRevision,
				Renewable:        record.Renewable,
			}, nil
		},
	})
}
