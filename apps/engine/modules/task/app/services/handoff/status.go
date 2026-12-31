package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type StatusQuery struct {
	TaskID string
	// IncludeEvidence asks for what an ended turn reported too, which is a slow
	// read of Codex of its own.
	IncludeEvidence bool
}

// StatusResult has the actions the task takes now. Without Observed the row is
// what was stored last, and the turn may have ended since. A turn that
// MayNeedApproval can wait for the owner in Codex, which nothing here can see.
//
// Evidence is what Codex reported of the ended turn that Reference names; Farol
// has checked none of it. EvidenceState says what became of an asked read and is
// empty without one. Evidence is there only when it is evidenceRead: none never
// means that the turn did nothing.
type StatusResult struct {
	Row             Row
	Reference       task.Reference
	Capabilities    task.Capabilities
	MayNeedApproval bool
	Observed        bool
	Evidence        *task.TurnEvidence
	EvidenceState   EvidenceState
}

// Status observes a running turn, or says that it did not.
func (call oneCall) Status(ctx context.Context, q StatusQuery) (*StatusResult, error) {
	s := call.s
	found, reader, err := s.told(ctx, call.by, q.TaskID)
	if err != nil {
		return nil, err
	}
	out, err := s.stated(ctx, call.by, reader, found, q.IncludeEvidence)
	if err := s.closing(ctx, call.by, reader, err); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Connector) Status(ctx context.Context, q StatusQuery) (*StatusResult, error) {
	return seen(ctx, c, func(ctx context.Context, calls calls) (*StatusResult, error) {
		return calls.Status(ctx, q)
	})
}

// stated is the status of a row that may be told under reader. What it looks at
// and reads is over the observing grant, what it offers is not.
func (s *Service) stated(ctx context.Context, by capability.HandoffParty, reader *capability.HandoffGrant, found *repo.Snapshot, evidence bool) (*StatusResult, error) {
	looking, end := s.looking(ctx)
	defer end()
	var observing *capability.HandoffGrant
	if found.Task.Unsettled(found.Pending) || evidence {
		observing = s.witnessing(looking, by, found.Task.Binding)
	}
	found, observing, observed, err := s.observe(ctx, looking, observing, found)
	if err != nil {
		return nil, err
	}
	stored := repo.ProfileTask{Snapshot: *found}
	if found.Pending != "" {
		op, err := s.d.Observation.Operation(ctx, reader, found.Pending)
		if err != nil {
			return nil, task.ErrUnknown
		}
		stored.Pending = op.Intent.Action
	}
	out := &StatusResult{Row: row(stored), Observed: observed, Reference: found.Task.Reference}
	if evidence {
		out.EvidenceState = evidenceTurnNotSeenEnded
		if observed && found.Pending == "" && found.Task.Lifecycle.Terminal() && found.Task.Reference.Complete(task.Codex) {
			// A turn whose work cannot be read is still a turn that ended.
			out.EvidenceState = evidenceUnreadable
			if observing != nil {
				if read, err := s.d.Lifetime.Evidence(looking, capability.HandoffScope{Grant: observing, Turn: found.Task.Admission.Binding.Current()}, found.Task.Reference); err == nil && observing.Authority.Recheck(looking, observing.Selection.Binding()) == nil {
					out.Evidence, out.EvidenceState = &read, evidenceRead
				}
			}
		}
	}
	// Last, for the route may go while Codex is read. Waiting for it is a part of
	// the look: it never takes the time that is kept to tell the stored row.
	out.Capabilities = s.offered(looking, by, found)
	out.MayNeedApproval = s.mayAsk(looking, found)
	return out, nil
}

// offered is what a change would be admitted to do now. Changes go only over the
// saved route, so nothing else offers one, and a route that does not hold for
// this caller offers nothing, which fails no status. Neither does a look whose
// time is over.
func (s *Service) offered(looking context.Context, by capability.HandoffParty, found *repo.Snapshot) task.Capabilities {
	if !s.rights.Control || looking.Err() != nil {
		return task.Capabilities{}
	}
	grant, err := s.d.Access.Enter(looking, by)
	if err != nil {
		return task.Capabilities{}
	}
	offered := s.d.Effects.Offered(looking, grant, found)
	if s.d.Access.Disclose(looking, by, grant) != nil {
		return task.Capabilities{}
	}
	return offered
}

// mayAsk says that a running turn may wait for an approval of the owner. A turn's
// own policy is not stored, so an unknown one may need approval: only the live
// saved route of the row's binding, where its turns ask nobody, says otherwise,
// and it is not waited for after the look.
func (s *Service) mayAsk(looking context.Context, found *repo.Snapshot) bool {
	if found.Task.Lifecycle != task.Running {
		return false
	}
	if looking.Err() != nil {
		return true
	}
	grant, err := s.d.Access.Current(looking, s.d.Grants)
	return err != nil || !grant.Selection.Binding().Same(found.Task.Binding) || grant.ApprovalPolicy != "never"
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
