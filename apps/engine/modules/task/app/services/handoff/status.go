package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ReadHandoffStatusCommand asks for one task. What it sees of a running turn it also stores.
type ReadHandoffStatusCommand struct {
	TaskID string
	// IncludeEvidence asks for what an ended turn reported too, which is a slow
	// read of Codex of its own.
	IncludeEvidence bool
}

// ReadHandoffStatusResult has the actions the task takes now. Without Observed the row is
// what was stored last, and the turn may have ended since. A turn that
// MayNeedApproval can wait for the owner in Codex, which nothing here can see.
//
// Evidence is what Codex reported of the ended turn that Reference names; Farol
// has checked none of it. EvidenceState says what became of an asked read and is
// empty without one. Evidence is there only when it is evidenceRead: none never
// means that the turn did nothing.
type ReadHandoffStatusResult struct {
	Row             Row
	Reference       task.Reference
	Capabilities    task.Capabilities
	MayNeedApproval bool
	Observed        bool
	Evidence        *task.TurnEvidence
	EvidenceState   EvidenceState
}

// ReadHandoffStatus observes a running turn, or says that it did not.
func (s *Service) ReadHandoffStatus(ctx context.Context, cmd ReadHandoffStatusCommand) (*ReadHandoffStatusResult, error) {
	return seen(ctx, s, func(ctx context.Context, one call) (*ReadHandoffStatusResult, error) {
		found, reader, err := one.told(ctx, cmd.TaskID)
		if err != nil {
			return nil, err
		}
		out, err := s.stated(ctx, one, reader, found, cmd.IncludeEvidence)
		if err := one.closing(ctx, reader, err); err != nil {
			return nil, err
		}
		return out, nil
	})
}

// stated is the status of a row that may be told under reader. What it looks at
// and reads is over the observing grant, what it offers is not.
func (s *Service) stated(ctx context.Context, one call, reader *capabilityport.HandoffGrant, found *repoport.Snapshot, evidence bool) (*ReadHandoffStatusResult, error) {
	looking, end := s.looking(ctx)
	defer end()
	var observing *capabilityport.HandoffGrant
	if found.Task.Unsettled(found.Pending) || evidence || s.followable(found) {
		observing = s.witnessing(looking, one, found.Task.Binding())
	}
	found, observing, observed, err := one.observe(ctx, looking, observing, found)
	if err != nil {
		return nil, err
	}
	stored := repoport.ProfileTask{Snapshot: *found}
	if found.Pending != "" {
		op, err := one.Observation.Operation(ctx, capabilityport.OperationParams{
			Grant:       reader,
			OperationID: found.Pending,
		})
		if err != nil {
			return nil, domain.ErrUnknown
		}
		stored.Pending = op.Intent.Action
	}
	out := &ReadHandoffStatusResult{
		Row:       row(stored),
		Observed:  observed,
		Reference: found.Task.Reference(),
	}
	if evidence {
		out.EvidenceState = evidenceTurnNotSeenEnded
		if observed && found.Pending == "" && found.Task.Lifecycle().Terminal() && found.Task.Reference().Complete(task.Codex) {
			// A turn whose work cannot be read is still a turn that ended.
			out.EvidenceState = evidenceUnreadable
			if observing != nil {
				if read, err := one.Lifetime.Evidence(looking, capabilityport.EvidenceParams{
					Scope: capabilityport.HandoffScope{
						Grant: observing,
						Turn:  found.Task.Admission().Binding.Current(),
					},
					At: found.Task.Reference(),
				}); err == nil && observing.Authority.Recheck(looking, observing.Selection.Binding()) == nil {
					out.Evidence, out.EvidenceState = &read, evidenceRead
				}
			}
		}
	}
	// Last, for the grant may go while Codex is read. Asking it again is a part of
	// the look: it never takes the time that is kept to tell the stored row.
	out.Capabilities = s.offered(looking, one, observing, found)
	out.MayNeedApproval = s.mayAsk(looking, one, found)
	return out, nil
}

// followable says that a continue may be offered for an ended row, which only a
// look at its Codex can tell.
func (s *Service) followable(found *repoport.Snapshot) bool {
	return s.d.Rights.Control && found.Pending == "" && found.Task.Allows(task.Continue, task.Capabilities{Continue: true})
}

// offered is what a change would be admitted to do now, under the grant that the
// row was looked at with: it has to hold still once they are computed. Without
// one, or once the look's time is over, nothing is offered, which fails no status.
func (s *Service) offered(looking context.Context, one call, grant *capabilityport.HandoffGrant, found *repoport.Snapshot) task.Capabilities {
	if !s.d.Rights.Control || grant == nil || looking.Err() != nil {
		return task.Capabilities{}
	}
	offered := one.Effects.Offered(looking, capabilityport.OfferedParams{
		Grant: grant,
		Found: found,
	})
	if one.Access.Disclose(looking, capabilityport.DiscloseParams{
		Party: one.by,
		Grant: grant,
	}) != nil {
		return task.Capabilities{}
	}
	return offered
}

// mayAsk says that a running turn may wait for an approval of the owner. A turn's
// own policy is not stored, so an unknown one may need approval: only the live
// saved route of the row's binding, where its turns ask nobody, says otherwise,
// and it is not waited for after the look.
func (s *Service) mayAsk(looking context.Context, one call, found *repoport.Snapshot) bool {
	if found.Task.Lifecycle() != task.Running {
		return false
	}
	if looking.Err() != nil {
		return true
	}
	grant, err := one.Access.Current(looking, s.d.Grants)
	return err != nil || !grant.Selection.Binding().Same(found.Task.Binding()) || grant.ApprovalPolicy != "never"
}

// EvidenceState is what became of an asked read of evidence.
type EvidenceState string

const (
	evidenceRead EvidenceState = "read"
	// The turn ended, and what it reported could not be read now: another read
	// runs, the call had too little time left, or Codex could not be read.
	evidenceUnreadable EvidenceState = "unreadable"
	// Nothing was read, for no end of the turn is seen.
	evidenceTurnNotSeenEnded EvidenceState = "turn_not_seen_ended"
)
