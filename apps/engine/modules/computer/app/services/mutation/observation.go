package mutation

import (
	"context"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Observation is one ordinary READ lease protecting a retained receipt
// lookup. It is unrelated to the original write lease and cannot dispatch
// another mutation. The trusted root selects the live connector and stable
// profile before any request lookup.
type Observation struct {
	profile, owner, computer string
	lease                    Execution
	clock                    port.Clock
	valid                    func(string) bool
}

var _ capability.CurrentMutationObservation = (*Observation)(nil)

// ObservationQuery admits one READ lease on the live slot.
type ObservationQuery struct{ Slot capability.Slot }

// ObservationResult is the admitted read authority.
type ObservationResult struct{ Observation *Observation }

// Observation admits one READ lease on the slot's route. A missing slot is
// the Unavailable refusal.
func (c *Connector) Observation(ctx context.Context, query ObservationQuery) (*ObservationResult, error) {
	if c == nil || query.Slot == nil || !query.Slot.Routed() {
		return nil, c.unavailable()
	}
	lease, err := query.Slot.Admit(ctx, authority.Read)
	if err != nil {
		return nil, err
	}
	return &ObservationResult{Observation: &Observation{profile: c.d.ProfileID, owner: c.d.OwnerID,
		computer: c.d.ComputerID, lease: lease, clock: c.d.Clock, valid: c.d.Valid}}, nil
}

func (c *Connector) unavailable() error {
	if c == nil || c.d.Unavailable == nil {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return c.d.Unavailable()
}

// WithMutationObservation runs inspect once under the lease's current READ
// authority for path in workspace.
func (s *Observation) WithMutationObservation(ctx context.Context, identity state.Identity, workspace, path string, inspect func() error) error {
	if s == nil || s.lease == nil || s.clock == nil || s.valid == nil || ctx == nil || ctx.Err() != nil || inspect == nil ||
		!state.ValidIdentity(identity) || identity.Scope != state.ScopeConnector || identity.OwnerID != s.owner ||
		identity.ProfileID != s.profile || identity.ComputerID != s.computer || !s.valid(workspace) || !state.RelativePath(path) {
		return authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	b := s.lease.Binding()
	if b.OwnerID != s.owner {
		return authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	calls := 0
	var inspected error
	err := s.lease.WithSnapshot(ctx, b.ParticipantID, func(snapshot port.AccessSnapshot) error {
		calls++
		reject := func(err error) error { inspected = err; return err }
		if calls != 1 {
			return reject(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"))
		}
		now := s.clock.Now()
		if ctx.Err() != nil || !now.Before(s.lease.Deadline()) {
			return reject(authority.Fail("AUTHORITY_EXPIRED", "task-grant"))
		}
		p, a := snapshot.Participant, snapshot.Approval
		if p == nil || a == nil || p.ParticipantID != b.ParticipantID || p.Grant.ComputerID != s.computer || a.ComputerID != s.computer {
			return reject(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy"))
		}
		scope, ok := authority.FindScope(p.Grant, workspace)
		if !ok || !authority.CanonicalPath(scope.Root) {
			return reject(authority.Fail("AUTHORITY_PATH_DENIED", "task-grant"))
		}
		action := authority.Action{Identity: b.Identity, Operation: authority.Operation{Kind: authority.Read,
			WorkspaceID: workspace, Path: strings.TrimSuffix(scope.Root, "/") + "/" + path}}
		if err := authority.AuthorizeComputer(p.Clone(), a.Clone(), action, now); err != nil {
			return reject(err)
		}
		return reject(inspect())
	})
	if err != nil {
		return err
	}
	if calls != 1 {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if ctx.Err() != nil {
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	return inspected
}
