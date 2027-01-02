package process

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// observationGuard shares current READ policy between live and retained readers.
// It has no execution lease, service, child, admission issuer or mutable owner.
type observationGuard struct {
	current   capabilityport.ProcessReader
	binding   authority.Binding
	deadline  time.Time
	connector process.ReadScope
	clock     clock.Clock
}

// newGuard holds what was started under the scope started to the current READ
// authority. It performs no owner or physical IO.
func newGuard(started process.ConnectorScope, full bool, current capabilityport.ProcessReader, workspace clientport.ObservationWorkspace, watch clock.Clock) (observationGuard, error) {
	var none observationGuard
	if current == nil || workspace == nil && !full || watch == nil {
		return none, fail("PROCESS_INPUT_INVALID", false)
	}
	selected := current.ConnectorScope()
	if !selected.Valid() {
		return none, fail("PROCESS_INPUT_INVALID", false)
	}
	binding, deadline := current.Binding(), current.Deadline()
	if err := started.Readable(selected, binding); err != nil {
		return none, err
	}
	now := watch.Now()
	guard := observationGuard{
		current:   current,
		binding:   binding,
		deadline:  deadline,
		connector: selected,
		clock:     watch,
	}
	if deadline.UnixMilli() <= 0 || deadline.UnixMilli() > 9007199254740991 || deadline.After(now.Add(authority.OrdinaryExecutionLifetime)) {
		return none, authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	if err := guard.selected(now); err != nil {
		return none, err
	}
	return guard, nil
}

func withObservedWorkspace(ctx context.Context, workspace clientport.ObservationWorkspace, seal process.Seal, current func(context.Context, func() error) error, disclose func() error) error {
	if seal.Full {
		return current(ctx, disclose)
	}
	// Current READ authority gates even the physical qualification lookup.
	if err := current(ctx, nil); err != nil {
		return err
	}
	// Physical qualification runs outside all Computer/admission/app gates.
	// Saved approval metadata cannot prove that the original root still exists.
	physical, err := workspace.ObserveWorkspace(ctx)
	if err != nil || physical == nil {
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	if physical.WorkspaceID != seal.WorkspaceID || physical.Root != seal.Root || physical.RootIdentity != seal.RootIdentity {
		return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
	}
	// Qualification may yield to withdrawal, expiry or workspace-policy changes.
	return current(ctx, disclose)
}

func (g observationGuard) selected(now time.Time) error {
	if now.UnixMilli() <= 0 || now.UnixMilli() > 9007199254740991 || !now.Before(g.deadline) {
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	// A producer cannot extend or replace the independent captured lifetime.
	if g.current.Binding() != g.binding || !g.current.Deadline().Equal(g.deadline) {
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	if g.current.ConnectorScope() != g.connector {
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	return nil
}

func (g observationGuard) withAuthority(ctx context.Context, seal process.Seal, disclose func() error) error {
	if ctx.Err() != nil {
		return fail("PROCESS_CANCELLED", false)
	}
	calls := 0
	var inspected error
	var grantExpiry, approvalExpiry time.Time
	err := g.current.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: g.binding.ParticipantID,
		Inspect: func(snapshot authority.Snapshot) error {
			calls++
			reject := func(err error) error { inspected = err; return err }
			if calls != 1 || snapshot.Participant == nil || snapshot.Approval == nil {
				return reject(fail("PROCESS_ADMISSION_UNAVAILABLE", false))
			}
			now := g.clock.Now()
			if err := g.selected(now); err != nil {
				return reject(err)
			}
			p, a := snapshot.Participant.Clone(), snapshot.Approval.Clone()
			grantExpiry, approvalExpiry = p.Grant.ExpiresAt, a.ExpiresAt
			if !now.Before(grantExpiry) || !now.Before(approvalExpiry) {
				return reject(authority.Fail("AUTHORITY_EXPIRED", "task-grant"))
			}
			if p.ParticipantID != g.binding.ParticipantID {
				return reject(authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant"))
			}
			if p.Grant.ComputerID != g.connector.ComputerID || a.ComputerID != g.connector.ComputerID ||
				p.Grant.ComputerGeneration != g.connector.ComputerGeneration || a.Generation != g.connector.ComputerGeneration {
				return reject(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy"))
			}
			action := authority.Action{
				Identity: g.binding.Identity,
				Operation: authority.Operation{
					Kind:        authority.Read,
					WorkspaceID: seal.WorkspaceID,
					Path:        seal.Cwd,
				},
			}
			if seal.Full {
				if p.Grant.Commands != authority.FullCommands || p.Grant.Network != authority.ApprovedNetwork || a.Network != authority.ApprovedNetwork {
					return reject(authority.Fail("AUTHORITY_COMMAND_DENIED", "computer-policy"))
				}
				action.Operation.Kind, action.Operation.Write = authority.Shell, true
			}
			if err := authority.AuthorizeComputer(p, a, action, now); err != nil {
				return reject(err)
			}
			if !seal.Full {
				// Restricted reads still need the same approved physical root.
				workspace, ok := authority.FindApproved(a, seal.WorkspaceID)
				if !ok || workspace.Root != seal.Root {
					return reject(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy"))
				}
			}
			if ctx.Err() != nil {
				return reject(fail("PROCESS_CANCELLED", false))
			}
			if disclose != nil {
				return reject(disclose())
			}
			return reject(nil)
		},
	})
	if err != nil {
		var known *domain.AuthorityFailure
		var local *domain.ProcessFailure
		if errors.As(err, &known) || errors.As(err, &local) {
			return err
		}
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	if calls != 1 {
		return fail("PROCESS_ADMISSION_UNAVAILABLE", false)
	}
	if ctx.Err() != nil {
		return fail("PROCESS_CANCELLED", false)
	}
	if inspected != nil {
		return inspected
	}
	// A callback may have passed and then returned late. Prepared output must
	// not escape after expiry or selected-value drift, even if the port returns
	// nil. Withdrawal/generation changes remain serialized by WithSnapshot.
	now := g.clock.Now()
	if err := g.selected(now); err != nil {
		return err
	}
	if !now.Before(grantExpiry) || !now.Before(approvalExpiry) {
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	return nil
}
