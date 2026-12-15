// Package connector owns one trusted external Computer connector lifetime.
// It stores only volatile liveness and an immutable ceiling; access Store remains
// the sole authority journal. It owns no Task, Chat, browser or provider lifecycle.
package connector

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	kernel "github.com/legrch/farol/pkg/kernel/domain/failure"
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
	gate                 port.ConnectorGate
	journal              port.ConnectorJournal
	guard                port.CurrentConnectorGuard
	launch               port.ConnectorLaunch
	ceiling              port.ConnectorExecutionCeiling
	binding              port.TaskBinding
	phase                phase
	clock                port.Clock
	verification         *verificationAttempt
	publicationConfirmed bool
	withdrawalConfirmed  bool
	ownerStopConfirmed   bool
}

var _ port.CurrentExecutionAdmission = (*Service)(nil)

// New is for trusted root, never a wire handler. It performs no persistence and
// starts pending even when the journal already contains this participant. Root
// must supply freshly minted lifetime correlations and a qualified host guard.
func New(gate port.ConnectorGate, journal port.ConnectorJournal, guard port.CurrentConnectorGuard, clock port.Clock, launch port.ConnectorLaunch) (*Service, error) {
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
		ceiling: port.ConnectorExecutionCeiling{Participant: p.Clone(), Approval: launch.Approval.Clone()},
		binding: port.TaskBinding{Identity: i.Identity, ParticipantID: p.ParticipantID, TurnID: launch.TurnCorrelation}}
	return s, nil
}

func cloneLaunch(v port.ConnectorLaunch) port.ConnectorLaunch {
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
func journalFailure(resume bool, result port.ConnectorPublication, err error) error {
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

// AfterPublication classifies a failure of the caller's own steps that run
// after Publish or Resume returned nil, while the participant is written and the
// caller has not yet settled. Such a failure is never a refusal: it is unknown
// with the publication code and its cause stays reachable. An error that already
// says unknown passes through, and nil stays nil.
func AfterPublication(err error) error {
	if err == nil || kernel.Marked(err) {
		return err
	}
	return unconfirmed(err)
}

// unconfirmed marks a failure that follows an acknowledged or possibly
// committed publication as unknown, whatever class its cause has.
func unconfirmed(cause error) error {
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "connector-owner"), cause)
}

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

// Publish attempts the original participant publication ONCE. Pending duplicate
// calls never dispatch another write. All journal IO occurs outside the gate.
// A late commit, lost reply, error or failed readback leaves liveness unavailable;
// there is no activation-from-status, replay or persisted positive restore API.
func (s *Service) Publish(ctx context.Context) error {
	return s.publish(ctx, false)
}

// Resume replaces Publish for an owner whose launch reuses the participant an
// earlier owner of the same backend lifetime and connector generation published
// and released. It is attempted ONCE with the same gates as Publish, but writes
// nothing: the journal must read back that exact live participant. A revoked,
// missing or differently sealed participant leaves this owner unavailable.
func (s *Service) Resume(ctx context.Context) error {
	return s.publish(ctx, true)
}

func (s *Service) publish(ctx context.Context, resume bool) error {
	if s == nil {
		return failure()
	}
	resumer, resumable := s.journal.(port.ConnectorResumer)
	s.gate.Lock()
	if s.phase != pending {
		s.gate.Unlock()
		return failure()
	}
	if resume && !resumable {
		s.phase = unavailable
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
	var result port.ConnectorPublication
	var err error
	if resume {
		result, err = resumer.ResumeConnector(ctx, input)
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

// WithCurrent provides an independent value under the synchronous owner gate.
// Pending/publishing is absent; unsettled/withdrawn is unavailable. No journal,
// filesystem, native host or provider call is made on entry. Only one workspace-parent
// mkdir or final file publication callback may run native IO under these locks.
// Trusted root approval renewal may also publish one prepared Store snapshot;
// staging, durability and readback stay outside, with no owner/Store reentry.
func (s *Service) WithCurrent(ctx context.Context, inspect func(*port.TaskBinding) error) error {
	if s == nil || inspect == nil {
		return failure()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "connector-owner")
	}
	if s.phase == unavailable || s.phase == withdrawn {
		return failure()
	}
	return s.guarded(ctx, func() error {
		if s.phase != active {
			return inspect(nil)
		}
		value := s.binding
		return inspect(&value)
	})
}

// Reconnect observes exact admission on this retained owner, never re-admission.
// It accepts no reconstructed IDs and returns an independent correlation value.
// Root retains the original issuer; this observation never constructs or renews
// one. Each operation still admits a fixed lease through current access/owner gates.
func (s *Service) Reconnect(ctx context.Context) (*port.TaskBinding, error) {
	var binding *port.TaskBinding
	err := s.WithCurrent(ctx, func(b *port.TaskBinding) error {
		if b == nil {
			return failure()
		}
		value := *b
		binding = &value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return binding, nil
}

// ExecutionCeiling exports a deep copy only after known original publication
// while this owner is current. Root alone maps it to execution's DTO, constructs
// the issuer once, and retains it through reconnect. Copies cannot mutate the
// stored seal or activate this owner; execution must keep using this exact owner
// as CurrentExecutionAdmission for every operation and final disclosure.
func (s *Service) ExecutionCeiling(ctx context.Context) (*port.ConnectorExecutionCeiling, error) {
	var ceiling *port.ConnectorExecutionCeiling
	err := s.WithCurrent(ctx, func(b *port.TaskBinding) error {
		if b == nil {
			return failure()
		}
		ceiling = &port.ConnectorExecutionCeiling{Participant: s.ceiling.Participant.Clone(), Approval: s.ceiling.Approval.Clone()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ceiling, nil
}

// Withdraw makes liveness negative FIRST, then publishes revocation outside the
// gate. It attempts persistence once even if admission is still pending. A late
// admission commit cannot reopen this owner; root must reconcile its retained
// journal separately without replaying Publish or this withdrawal.
// WithdrawOriginalStop consumes the existing connector participant exactly
// once under its original C7 parent. Ordinary connector withdrawal is not a
// fallback after C7 fences the current approval gate.
func (s *Service) WithdrawOriginalStop(ctx context.Context, parentID string) error {
	if s == nil || parentID == "" {
		return failure()
	}
	writer, ok := s.journal.(port.OriginalStopWithdrawer)
	if !ok {
		return failure()
	}
	s.gate.Lock()
	if s.phase == withdrawn || ctx == nil || ctx.Err() != nil {
		s.gate.Unlock()
		return failure()
	}
	s.phase = withdrawn
	id := s.binding.ParticipantID
	s.gate.Unlock()
	if err := writer.WithdrawConnectorForStop(ctx, parentID, id); err != nil {
		return classify(err)
	}
	s.gate.Lock()
	s.withdrawalConfirmed = s.publicationConfirmed && ctx.Err() == nil
	s.gate.Unlock()
	return nil
}

// Release ends this owner's liveness FIRST and keeps its known participant
// live in the journal for a later owner of the same connector generation, which
// must Resume it through its own host guard. It writes nothing. Without a known
// publication or resume readback it refuses, and the caller must Withdraw.
func (s *Service) Release(ctx context.Context) error {
	if s == nil || ctx == nil {
		return failure()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.phase == withdrawn || !s.publicationConfirmed || ctx.Err() != nil {
		return failure()
	}
	s.phase = withdrawn
	return nil
}

func (s *Service) Withdraw(ctx context.Context) error {
	if s == nil {
		return failure()
	}
	s.gate.Lock()
	if s.phase == withdrawn {
		s.gate.Unlock()
		return failure()
	}
	s.phase = withdrawn
	id := s.binding.ParticipantID
	s.gate.Unlock()
	if err := s.journal.WithdrawConnector(ctx, id); err != nil {
		return classify(err)
	}
	s.gate.Lock()
	s.withdrawalConfirmed = s.publicationConfirmed && ctx != nil && ctx.Err() == nil
	s.gate.Unlock()
	return nil
}
