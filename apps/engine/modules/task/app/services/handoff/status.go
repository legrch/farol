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
	found, reader, err := s.told(ctx, call.caller, q.TaskID)
	if err != nil {
		return nil, err
	}
	looking, end := s.looking(ctx)
	defer end()
	var observing *capability.HandoffGrant
	if unsettled(found) || q.IncludeEvidence || s.rights.Control {
		observing = s.witnessing(looking, found.Task.Binding)
	}
	found, observing, observed, err := s.observe(ctx, looking, observing, found)
	if err != nil {
		return nil, err
	}
	stored := repo.ProfileTask{Snapshot: *found}
	if found.Pending != "" {
		op, err := s.operation(ctx, reader, found.Pending)
		if err != nil {
			return nil, task.ErrUnknown
		}
		stored.Pending = op.Intent.Action
	}
	// An agent's turn asks nobody, which its reading grant says too.
	policy, offered := reader.ApprovalPolicy, task.Capabilities{}
	if observing != nil {
		policy = observing.ApprovalPolicy
		if s.rights.Control {
			offered = s.now(ctx, observing, found)
		}
	}
	out := &StatusResult{Row: row(stored), Observed: observed, Reference: found.Task.Reference, Capabilities: offered,
		MayNeedApproval: found.Task.Lifecycle == task.Running && policy != "never"}
	if q.IncludeEvidence {
		out.EvidenceState = evidenceTurnNotSeenEnded
		if observed && found.Pending == "" && found.Task.Lifecycle.Terminal() && found.Task.Reference.Complete(task.Codex) {
			// A turn whose work cannot be read is still a turn that ended.
			out.EvidenceState = evidenceUnreadable
			if observing != nil {
				if read, err := s.d.Lifetime.Evidence(looking, scope(observing, found.Task.Admission.Binding), found.Task.Reference); err == nil && observing.Authority.Recheck(looking, observing.Selection.Binding()) == nil {
					out.Evidence, out.EvidenceState = &read, evidenceRead
				}
			}
		}
	}
	if err := s.discloseJournal(ctx, call.caller, reader); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Connector) Status(ctx context.Context, q StatusQuery) (*StatusResult, error) {
	return seen(ctx, c, func(ctx context.Context, calls calls) (*StatusResult, error) {
		return calls.Status(ctx, q)
	})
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
