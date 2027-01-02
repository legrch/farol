// Package execution reissues time under the existing Computer authority owner.
// Each returned lease belongs to one operation; this capability stores no mutable
// current execution, Task/Turn lifecycle, journal, executor or retry state.
package execution

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Capability belongs to trusted composition and issues leases under one sealed
// ceiling. The ceiling comes from trusted existing admission/launch composition,
// never a request. Reissue requires both this sealed policy and independently
// current task and Computer owners. A restart must restore the original admitted
// seal.
//
// A route captures the selected live Chat owner and native Computer owner;
// wire IDs select neither. It owns no positive admission cache and never opens,
// restores or repairs state.
type Capability struct {
	access  repoport.AccessRepository
	tasks   peerport.CurrentTaskAdmission
	ceiling connector.ExecutionCeiling

	// Sealed is a route's own approval ceiling, kept only to explain a refusal
	// it already made; it never admits, renews or widens anything.
	Sealed authority.Approval
	// native is the file client of a route. An issuer alone has none.
	native clientport.Workspace
	// Clock is set by New alone, beside the access and the current task: a
	// Capability without it issues nothing.
	Clock clock.Clock
	// BeforeAdmission is the join only trusted composition selects. A fixed
	// lease never calls it again at disclosure, cancellation or publication.
	BeforeAdmission func(context.Context) error
}

var _ capabilityport.ReadRoute = (*Capability)(nil)
var _ capabilityport.IntentIssuer = (*Capability)(nil)

// New returns an issuer over its own copy of seal.
func New(access repoport.AccessRepository, tasks peerport.CurrentTaskAdmission, now clock.Clock, seal connector.ExecutionCeiling) (*Capability, error) {
	if access == nil || tasks == nil || now == nil {
		return nil, unavailable()
	}
	seal.Participant = seal.Participant.Clone()
	seal.Approval = seal.Approval.Clone()
	return &Capability{
		access:  access,
		tasks:   tasks,
		Clock:   now,
		ceiling: seal,
	}, nil
}

// NewRoute builds a route over existing consumer ports.
func NewRoute(access repoport.AccessRepository, current peerport.CurrentTaskAdmission, seal connector.ExecutionCeiling, native clientport.Workspace, now clock.Clock) (*Capability, error) {
	if native == nil {
		return nil, unavailable()
	}
	route, err := New(access, current, now, seal)
	if err != nil {
		return nil, err
	}
	route.Sealed, route.native = seal.Approval.Clone(), native
	return route, nil
}

// issue is New behind the issuer port, over the ceiling's two parts.
func issue(access repoport.AccessRepository, tasks peerport.CurrentTaskAdmission, now clock.Clock, participant authority.Participant, approval authority.Approval) (capabilityport.IntentIssuer, error) {
	c, err := New(access, tasks, now, connector.ExecutionCeiling{
		Participant: participant,
		Approval:    approval,
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

func unavailable() error {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}

func cancelled(ctx context.Context) error {
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	return nil
}

func classified(err error) error {
	var f *domain.AuthorityFailure
	if errors.As(err, &f) {
		return err
	}
	return unavailable()
}

// Computer qualifies native state before entering either inspect callback.
// The task projection is synchronous and performs no native IO on entry. Only
// one workspace-parent mkdir or final file publication callback may run native
// IO under the current owners. Shared activation must adopt this one access-before-task order.
func (c *Capability) withCurrent(ctx context.Context, expected *authority.Binding, inspect func(authority.Binding, authority.Snapshot) error) error {
	if err := cancelled(ctx); err != nil {
		return err
	}
	snapshotCalls := 0
	var snapshotResult error
	err := c.access.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: c.ceiling.Participant.ParticipantID,
		Inspect: func(snapshot authority.Snapshot) (callbackErr error) {
			defer func() { snapshotResult = callbackErr }()
			snapshotCalls++
			if snapshotCalls != 1 {
				return unavailable()
			}
			if err := cancelled(ctx); err != nil {
				return err
			}
			if snapshot.Participant == nil || snapshot.Participant.ParticipantID != c.ceiling.Participant.ParticipantID {
				return authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
			}
			if !authority.SameParticipantCeiling(*snapshot.Participant, c.ceiling.Participant) {
				return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
			}
			if snapshot.Approval == nil {
				return authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-policy")
			}
			if !authority.SameApprovalPolicy(*snapshot.Approval, c.ceiling.Approval) {
				return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
			}
			calls := 0
			var taskResult error
			err := c.tasks.WithCurrent(ctx, func(binding *authority.Binding) (callbackErr error) {
				defer func() { taskResult = callbackErr }()
				calls++
				if calls != 1 {
					return unavailable()
				}
				if err := cancelled(ctx); err != nil {
					return err
				}
				if binding == nil || binding.TurnID == "" || binding.ParticipantID != c.ceiling.Participant.ParticipantID || binding.Identity != c.ceiling.Participant.Grant.Identity || expected != nil && *binding != *expected {
					return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
				}
				return inspect(*binding, snapshot)
			})
			if err != nil {
				return classified(err)
			}
			if calls != 1 {
				return unavailable()
			}
			return taskResult
		},
	})
	if err != nil {
		return classified(err)
	}
	if snapshotCalls != 1 {
		return unavailable()
	}
	return snapshotResult
}

func (c *Capability) admit(ctx context.Context, kind authority.Capability, catalogue bool) (*granted, error) {
	var out *granted
	err := c.withCurrent(ctx, nil, func(binding authority.Binding, snapshot authority.Snapshot) error {
		p, a := snapshot.Participant.Clone(), snapshot.Approval.Clone()
		emptyCatalogue := catalogue && authority.Folderless(a, p)
		if err := authority.CapabilityRefusal(kind, capabilityport.FullObservation, p.Grant, a, emptyCatalogue); err != nil {
			return err
		}
		now := c.Clock.Now()
		g := p.Grant
		input := authority.Admission{
			Identity:           g.Identity,
			AuthorityID:        g.AuthorityID,
			ComputerID:         g.ComputerID,
			ComputerGeneration: g.ComputerGeneration,
			Policy:             g.Policy,
		}
		outer, err := authority.Reissue(a, input, now, authority.TaskGrantLifetime)
		if err != nil {
			return err
		}
		// Derive validates current permission through the existing mechanism. Keep
		// the sealed inherited restrictions/provenance; change time alone.
		p.Grant.ExpiresAt = outer.ExpiresAt
		fixed, err := authority.Lease(p, a, now, authority.ExecutionLifetime(kind, g, a))
		if err != nil {
			return err
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		out = &granted{
			issuer:  c,
			binding: binding,
			fixed:   *fixed,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, unavailable()
	}
	return out, nil
}

func expect(lease *granted, err error, expected authority.Binding) (capabilityport.ExecutionAccessRepository, error) {
	if err != nil {
		return nil, authority.RouteRefusal(err)
	}
	if lease.Binding() != expected {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	return lease, nil
}

// admitCatalogue permits discovery without List only for an explicitly empty
// or shell-only approval with no folders.
func (c *Capability) admitCatalogue(ctx context.Context) (*granted, error) {
	if err := c.join(ctx); err != nil {
		return nil, err
	}
	return c.admit(ctx, authority.List, true)
}

// admitJoined joins the pre-admission step and admits one lease of kind.
func (c *Capability) admitJoined(ctx context.Context, kind authority.Capability) (*granted, error) {
	if err := c.join(ctx); err != nil {
		return nil, err
	}
	return c.admit(ctx, kind, false)
}

func (c *Capability) join(ctx context.Context) error {
	if c.BeforeAdmission == nil {
		return nil
	}
	return c.BeforeAdmission(ctx)
}
