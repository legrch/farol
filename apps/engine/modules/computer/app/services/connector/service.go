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
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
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
	ceiling              capability.ConnectorExecutionCeiling
	binding              peer.TaskBinding
	phase                phase
	clock                port.Clock
	verification         *verificationAttempt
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
		ceiling: capability.ConnectorExecutionCeiling{Participant: p.Clone(), Approval: launch.Approval.Clone()},
		binding: peer.TaskBinding{Identity: i.Identity, ParticipantID: p.ParticipantID, TurnID: launch.TurnCorrelation}}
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

// PublishCommand publishes the participant sealed at construction.
type PublishCommand struct{}

// PublishResult is empty: an error is the only other answer.
type PublishResult struct{}

// Publish attempts the original participant publication ONCE. Pending duplicate
// calls never dispatch another write. All journal IO occurs outside the gate.
// A late commit, lost reply, error or failed readback leaves liveness unavailable;
// there is no activation-from-status, replay or persisted positive restore API.
func (s *Service) Publish(ctx context.Context, _ PublishCommand) (*PublishResult, error) {
	if err := s.publish(ctx, false); err != nil {
		return nil, err
	}
	return &PublishResult{}, nil
}

// ResumeCommand takes over the released participant sealed at construction.
type ResumeCommand struct{}

// ResumeResult is empty: an error is the only other answer.
type ResumeResult struct{}

// Resume replaces Publish for an owner whose launch reuses the participant an
// earlier owner of the same backend lifetime and connector generation published
// and released. It is attempted ONCE with the same gates as Publish, but writes
// nothing: the journal must read back that exact live participant. A revoked,
// missing or differently sealed participant leaves this owner unavailable.
func (s *Service) Resume(ctx context.Context, _ ResumeCommand) (*ResumeResult, error) {
	if err := s.publish(ctx, true); err != nil {
		return nil, err
	}
	return &ResumeResult{}, nil
}

func (s *Service) publish(ctx context.Context, resume bool) error {
	if s == nil {
		return failure()
	}
	resumer, resumable := s.journal.(repo.ConnectorResumer)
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
	var result repo.ConnectorPublication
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

// WithCurrentCommand runs Inspect over the current task correlation. It is a
// command: a failed guard makes the owner unavailable, and Inspect may publish.
type WithCurrentCommand struct{ Inspect func(*peer.TaskBinding) error }

// WithCurrentResult is empty: Inspect receives the value under the gates.
type WithCurrentResult struct{}

// WithCurrent provides an independent value under the synchronous owner gate.
// Pending/publishing is absent; unsettled/withdrawn is unavailable. No journal,
// filesystem, native host or provider call is made on entry. Only one workspace-parent
// mkdir or final file publication callback may run native IO under these locks.
// Trusted root approval renewal may also publish one prepared Store snapshot;
// staging, durability and readback stay outside, with no owner/Store reentry.
func (s *Service) WithCurrent(ctx context.Context, q WithCurrentCommand) (*WithCurrentResult, error) {
	if err := s.withCurrent(ctx, q.Inspect); err != nil {
		return nil, err
	}
	return &WithCurrentResult{}, nil
}

func (s *Service) withCurrent(ctx context.Context, inspect func(*peer.TaskBinding) error) error {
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

// ReconnectQuery observes the retained admission; it admits nothing.
type ReconnectQuery struct{}

// ReconnectResult is an independent copy of the owner's task correlation.
type ReconnectResult struct{ Binding peer.TaskBinding }

// Reconnect observes exact admission on this retained owner, never re-admission.
// It accepts no reconstructed IDs and returns an independent correlation value.
// Root retains the original issuer; this observation never constructs or renews
// one. Each operation still admits a fixed lease through current access/owner gates.
func (s *Service) Reconnect(ctx context.Context, _ ReconnectQuery) (*ReconnectResult, error) {
	var result *ReconnectResult
	err := s.withCurrent(ctx, func(b *peer.TaskBinding) error {
		if b == nil {
			return failure()
		}
		result = &ReconnectResult{Binding: *b}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ExecutionCeilingQuery reads the sealed ceiling of a current owner.
type ExecutionCeilingQuery struct{}

// ExecutionCeilingResult is a deep copy of the seal.
type ExecutionCeilingResult struct {
	Ceiling capability.ConnectorExecutionCeiling
}

// ExecutionCeiling exports a deep copy only after known original publication
// while this owner is current. Root alone maps it to execution's DTO, constructs
// the issuer once, and retains it through reconnect. Copies cannot mutate the
// stored seal or activate this owner; execution must keep using this exact owner,
// through Borrow, as CurrentTaskAdmission for every operation and final disclosure.
func (s *Service) ExecutionCeiling(ctx context.Context, _ ExecutionCeilingQuery) (*ExecutionCeilingResult, error) {
	var result *ExecutionCeilingResult
	err := s.withCurrent(ctx, func(b *peer.TaskBinding) error {
		if b == nil {
			return failure()
		}
		result = &ExecutionCeilingResult{Ceiling: capability.ConnectorExecutionCeiling{Participant: s.ceiling.Participant.Clone(), Approval: s.ceiling.Approval.Clone()}}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// WithdrawOriginalStopCommand names the original C7 parent that consumes the
// participant.
type WithdrawOriginalStopCommand struct{ ParentID string }

// WithdrawOriginalStopResult is empty: an error is the only other answer.
type WithdrawOriginalStopResult struct{}

// WithdrawOriginalStop consumes the existing connector participant exactly
// once under its original C7 parent. Ordinary connector withdrawal is not a
// fallback after C7 fences the current approval gate.
func (s *Service) WithdrawOriginalStop(ctx context.Context, cmd WithdrawOriginalStopCommand) (*WithdrawOriginalStopResult, error) {
	if s == nil || cmd.ParentID == "" {
		return nil, failure()
	}
	writer, ok := s.journal.(repo.OriginalStopWithdrawer)
	if !ok {
		return nil, failure()
	}
	s.gate.Lock()
	if s.phase == withdrawn || ctx == nil || ctx.Err() != nil {
		s.gate.Unlock()
		return nil, failure()
	}
	s.phase = withdrawn
	id := s.binding.ParticipantID
	s.gate.Unlock()
	if err := writer.WithdrawConnectorForStop(ctx, cmd.ParentID, id); err != nil {
		return nil, classify(err)
	}
	s.gate.Lock()
	s.withdrawalConfirmed = s.publicationConfirmed && ctx.Err() == nil
	s.gate.Unlock()
	return &WithdrawOriginalStopResult{}, nil
}

// ReleaseCommand ends liveness and keeps the participant.
type ReleaseCommand struct{}

// ReleaseResult is empty: an error is the only other answer.
type ReleaseResult struct{}

// Release ends this owner's liveness FIRST and keeps its known participant
// live in the journal for a later owner of the same connector generation, which
// must Resume it through its own host guard. It writes nothing. Without a known
// publication or resume readback it refuses, and the caller must Withdraw.
func (s *Service) Release(ctx context.Context, _ ReleaseCommand) (*ReleaseResult, error) {
	if s == nil || ctx == nil {
		return nil, failure()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.phase == withdrawn || !s.publicationConfirmed || ctx.Err() != nil {
		return nil, failure()
	}
	s.phase = withdrawn
	return &ReleaseResult{}, nil
}

// WithdrawCommand revokes the participant.
type WithdrawCommand struct{}

// WithdrawResult is empty: an error is the only other answer.
type WithdrawResult struct{}

// Withdraw makes liveness negative FIRST, then publishes revocation outside the
// gate. It attempts persistence once even if admission is still pending. A late
// admission commit cannot reopen this owner; root must reconcile its retained
// journal separately without replaying Publish or this withdrawal.
func (s *Service) Withdraw(ctx context.Context, _ WithdrawCommand) (*WithdrawResult, error) {
	if s == nil {
		return nil, failure()
	}
	s.gate.Lock()
	if s.phase == withdrawn {
		s.gate.Unlock()
		return nil, failure()
	}
	s.phase = withdrawn
	id := s.binding.ParticipantID
	s.gate.Unlock()
	if err := s.journal.WithdrawConnector(ctx, id); err != nil {
		return nil, classify(err)
	}
	s.gate.Lock()
	s.withdrawalConfirmed = s.publicationConfirmed && ctx != nil && ctx.Err() == nil
	s.gate.Unlock()
	return &WithdrawResult{}, nil
}
