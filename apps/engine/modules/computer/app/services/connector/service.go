// Package connector owns one trusted external Computer connector lifetime.
// It stores only volatile liveness and an immutable ceiling; access Store remains
// the sole authority journal. It owns no Task, Chat, browser or provider lifecycle.
package connector

import (
	"context"
	"errors"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type phase uint8

const (
	pending phase = iota
	publishing
	active
	unavailable
	withdrawn
)

type Service struct {
	gate                 client.ConnectorGate
	journal              repo.ConnectorJournal
	guard                capability.CurrentConnectorGuard
	launch               repo.ConnectorLaunch
	ceiling              connectordomain.ExecutionCeiling
	binding              authority.Binding
	phase                phase
	clock                port.Clock
	publicationConfirmed bool
	withdrawalConfirmed  bool
	ownerStopConfirmed   bool
}

// New is for trusted root, never a wire handler. It performs no persistence and
// starts pending even when the journal already contains this participant. Root
// must supply freshly minted lifetime correlations and a qualified host guard.
func New(gate client.ConnectorGate, journal repo.ConnectorJournal, guard capability.CurrentConnectorGuard, clock port.Clock, launch repo.ConnectorLaunch) (*Service, error) {
	h := launch.Host
	i := launch.Admission
	if gate == nil || journal == nil || guard == nil || clock == nil || h.ProfileID == "" || h.BackendGeneration == "" || h.BuildID == "" || h.RuntimeID == "" || h.LaunchDigest == "" || h.ConnectorGeneration == 0 || i.OwnerID == "" || i.SessionID == "" || i.TaskID == "" || i.TaskEpoch == 0 || i.AuthorityID == "" || launch.Participant.ParticipantID == "" || launch.TurnCorrelation == "" {
		return nil, failure()
	}
	launch = cloneLaunch(launch)
	g, err := authority.Derive(launch.Approval, launch.Admission, clock.Now())
	if err != nil {
		return nil, err
	}
	p, err := authority.Create(*g, launch.Participant)
	if err != nil {
		return nil, err
	}
	s := &Service{gate: gate, journal: journal, guard: guard, launch: launch, clock: clock,
		ceiling: connectordomain.ExecutionCeiling{Participant: p.Clone(), Approval: launch.Approval.Clone()},
		binding: authority.Binding{Identity: i.Identity, ParticipantID: p.ParticipantID, TurnID: launch.TurnCorrelation}}
	return s, nil
}

func cloneLaunch(v repo.ConnectorLaunch) repo.ConnectorLaunch {
	v.Approval = v.Approval.Clone()
	v.Admission.Policy = (authority.Grant{Policy: v.Admission.Policy}).Clone().Policy
	return v
}
func failure() error {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner")
}
func classify(err error) error {
	var f *authority.Failure
	if errors.As(err, &f) {
		return err
	}
	return failure()
}

// publicationUnknown classifies a failure after the journal call was
// dispatched. A clean refusal the journal itself reports keeps its class, and an
// error that already says the effect is unknown passes through untouched.
// Anything else (a lost reply, an unclassified error, a readback that does not
// match) may follow a committed publication, so it is unknown with the
// publication code and the cause stays reachable. cause may be nil.
func publicationUnknown(cause error) error {
	if cause != nil {
		switch kernel.Of(cause) {
		case kernel.Refused, kernel.Unavailable:
			return classify(cause)
		}
		if kernel.Marked(cause) {
			return cause
		}
	}
	return unconfirmed(cause)
}

// journalFailure classifies a failed or unverifiable journal call. Resume
// writes nothing, so only an error that already says unknown stays unknown and
// anything else is a refusal. A publication whose result acknowledges the
// original write is unknown whatever error comes with it; otherwise the rule of
// publicationUnknown applies.
func journalFailure(resume bool, result repo.ConnectorPublication, err error) error {
	switch {
	case resume && err != nil && kernel.Marked(err):
		return err
	case resume && err != nil:
		return classify(err)
	case resume:
		return failure()
	case result.OriginalPublished:
		return unconfirmed(err)
	}
	return publicationUnknown(err)
}

// unconfirmed marks a failure that follows an acknowledged or possibly
// committed publication as unknown, whatever class its cause has.
func unconfirmed(cause error) error { return connectordomain.Unconfirmed(cause) }

// guarded runs under the owner gate. Host loss/settings fences are terminal for
// this owner; a later positive guard value cannot reactivate it. Consumer errors
// (for example capability denial) do not revoke an otherwise current connector.
func (s *Service) guarded(ctx context.Context, inspect func() error) error {
	calls := 0
	var callbackErr error
	valid := false
	err := s.guard.WithConnectorCurrent(ctx, s.launch.Host, func(current bool) error {
		calls++
		if calls != 1 || !current {
			callbackErr = failure()
			return callbackErr
		}
		valid = true
		callbackErr = inspect()
		return callbackErr
	})
	if calls != 1 || !valid || err != nil && (callbackErr == nil || !errors.Is(err, callbackErr)) {
		s.phase = unavailable
		return failure()
	}
	return callbackErr
}

func (s *Service) publish(ctx context.Context, resume bool) error {
	if s == nil {
		return failure()
	}
	s.gate.Lock()
	if s.phase != pending {
		s.gate.Unlock()
		return failure()
	}
	if ctx.Err() != nil {
		s.phase = unavailable
		s.gate.Unlock()
		return failure()
	}
	if err := s.guarded(ctx, func() error { return nil }); err != nil {
		s.gate.Unlock()
		return err
	}
	s.phase = publishing
	input := cloneLaunch(s.launch)
	s.gate.Unlock()
	var result repo.ConnectorPublication
	var err error
	if resume {
		result, err = s.journal.ResumeConnector(ctx, input)
	} else {
		result, err = s.journal.PublishConnector(ctx, input)
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.phase != publishing {
		// A concurrent withdrawal fenced this owner while the journal call ran.
		if resume {
			return failure()
		}
		return journalFailure(false, result, err)
	}
	// A resumed participant keeps its original admission expiry; time is not
	// part of the seal and execution reissues it from current approval.
	known := resume && !result.OriginalPublished || !resume && result.OriginalPublished && result.Participant.Grant.ExpiresAt.Equal(s.ceiling.Participant.Grant.ExpiresAt)
	if err != nil || ctx.Err() != nil || !known || result.Revision == 0 || !authority.SameParticipantCeiling(result.Participant, s.ceiling.Participant) || !authority.SameApprovalPolicy(result.Approval, s.ceiling.Approval) {
		s.phase = unavailable
		return journalFailure(resume, result, err)
	}
	if err = s.guarded(ctx, func() error { s.phase = active; return nil }); err != nil {
		if resume {
			return err
		}
		// The original publication was acknowledged; a later fence cannot undo it.
		return unconfirmed(err)
	}
	// Retain only the known original publication (or resume readback)
	// acknowledgement. A later negative currentness check cannot erase it or
	// reactivate this owner.
	s.publicationConfirmed = true
	return nil
}

// withCurrent provides an independent value under the synchronous owner gate.
// Pending/publishing is absent; unsettled/withdrawn is unavailable. No journal,
// filesystem, native host or provider call is made on entry. Only one workspace-parent
// mkdir or final file publication callback may run native IO under these locks.
// Trusted root approval renewal may also publish one prepared Store snapshot;
// staging, durability and readback stay outside, with no owner/Store reentry.
func (s *Service) withCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	if s == nil || inspect == nil {
		return failure()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if s.phase == unavailable || s.phase == withdrawn {
		return failure()
	}
	// The guard reads a done request as lost host authority, which is terminal
	// for this owner. A caller that gave up while the guard waited for its gates
	// revokes nothing, so its cancellation is judged here, once the host is known
	// to be current.
	return s.guarded(context.WithoutCancel(ctx), func() error {
		if ctx.Err() != nil {
			return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
		}
		if s.phase != active {
			return inspect(nil)
		}
		value := s.binding
		return inspect(&value)
	})
}
