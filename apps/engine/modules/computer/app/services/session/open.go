package session

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Open attempts are bounded per recent window so a launch storm cannot drain
// the finite pools behind them. Those pools remain: each Open and each Close
// claims one ingress operation ID that stays claimed for the backend lifetime
// (no count bound, never evicted; a durable record is deferred). Reconnects of
// one connector generation reuse one durable participant; a new generation or
// backend lifetime admits one more, bounded by the access Store.
const (
	OpenBurst  = 32
	OpenWindow = 10 * time.Minute
)

// OpenCommand opens the backend lifetime's connector slot. The caller has
// already validated the request's wire shape; the caller supplies exact
// acknowledged Settings provenance, never workspaces, capabilities or
// execution IDs. Challenge and LifecycleRoot are absent when nil; a lifecycle
// root needs a challenge. RecoveryFrom names the closed slot an automatic
// recovery Open replaces.
type OpenCommand struct {
	OperationID         string
	Publication         connector.Publication
	RuntimeID           string
	ConnectorGeneration string
	LaunchDigest        string
	Challenge           *string
	LifecycleRoot       *string
	RecoveryFrom        *connector.Binding
}

// shaped reports a command within the limits of the values it names. A
// lifecycle root has none: the codec judges it.
func (c OpenCommand) shaped() bool {
	return c.Publication.Valid() && connector.ValidID(c.RuntimeID) && connector.ValidDecimal(c.ConnectorGeneration) &&
		connector.ValidDigest(c.LaunchDigest) && (c.Challenge == nil || connector.ValidDigest(*c.Challenge)) &&
		(c.RecoveryFrom == nil || c.RecoveryFrom.Valid())
}

// OpenResult is what the opened slot reports.
type OpenResult struct {
	Opened connector.Opened
}

// Unpublished is the failure of an Open which published nothing: every one
// before the first possible participant publication, and no other. It says
// nothing of an earlier Open, whose slot may be what refused this one.
type Unpublished struct{ cause error }

func (e *Unpublished) Error() string { return e.cause.Error() }
func (e *Unpublished) Unwrap() error { return e.cause }

// Limited refuses an Open for the number made within OpenWindow: only time
// helps, and Until is when the next one is admitted.
type Limited struct {
	Until time.Time
	cause error
}

func (e *Limited) Error() string { return e.cause.Error() }
func (e *Limited) Unwrap() error { return e.cause }

// Code is the code of the refusal, which its cause does not have.
func (e *Limited) Code() string { return capability.CodeStartLimit }

// Open opens the one connector slot of this backend lifetime.
//
// Before the first possible participant publication every failure is a
// refusal, told as Unpublished: the admitted attempt first retires the
// closed origin's owner stop presentation and consumes a recovery origin,
// even when it is refused; a refusal before the operation claim consumes
// neither the claim nor the attempt window, and every later one has consumed
// both. The slot is installed before the publication. Every failure after it
// is unknown (connector.AfterPublication), keeps its cause, closes the
// slot's guard and leaves the slot installed with its startup uncertain, so
// its Close or Shutdown settles it and nothing is ever republished.
//
// The PublicationGate is taken after the approval refresh, which takes it
// itself, and held to return; a recovery reservation is released inside it.
func (s *Service[A]) Open(ctx context.Context, cmd OpenCommand) (*OpenResult, error) {
	// Set right before the first possible publication, and never cleared.
	published := false
	opened, err := s.open(ctx, cmd, &published)
	if err != nil && !published {
		return nil, &Unpublished{cause: err}
	}
	return opened, err
}

func (s *Service[A]) open(ctx context.Context, cmd OpenCommand, published *bool) (*OpenResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	// Any new admission attempt retires the prior negative presentation, even
	// when this attempt is refused before publication.
	if s.closed != nil {
		s.closed.OwnerStopped = false
	}
	origin, err := s.consumeRecovery(cmd)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || s.lifetime.Err() != nil || s.current != nil {
		return nil, s.unavailable()
	}
	if !s.openAttemptAvailable() {
		return nil, &Limited{Until: s.reopens(), cause: s.unavailable()}
	}
	if s.home.Composition().Foreign {
		return nil, s.unavailable()
	}
	if cmd.LifecycleRoot != nil && (cmd.Challenge == nil || !s.codec.ValidLifecycleRoot(*cmd.LifecycleRoot)) {
		return nil, s.unavailable()
	}
	if err = s.root.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	s.recentOpens = append(s.recentOpens, s.clock.Now())
	// A genuinely new Open may follow long idle or a confirmed Close. Join the
	// same standing Settings consent before acquiring the publication gate;
	// the refresh takes that gate itself. Exact publication is checked again.
	if err = s.settings.SettingsCurrent(ctx, cmd.Publication); err != nil {
		return nil, err
	}
	if err = s.settings.RefreshApproval(ctx); err != nil {
		return nil, err
	}
	var result *OpenResult
	err = s.gate.HoldPublication(func() error {
		var err error
		result, err = s.publish(ctx, cmd, origin, published)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// OpenLimitQuery asks whether the present window admits one more Open.
type OpenLimitQuery struct{}

// OpenLimitResult is its answer. Reached: an Open asked now would be refused,
// and the window alone changes that, at Until.
type OpenLimitResult struct {
	Reached bool
	Until   time.Time
}

// OpenLimit is asked before anything is stopped or written for an Open. Time
// only frees room, so a false answer still holds for a caller that alone opens.
func (s *Service[A]) OpenLimit(ctx context.Context, _ OpenLimitQuery) (*OpenLimitResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if s.openAttemptAvailable() {
		return &OpenLimitResult{}, nil
	}
	return &OpenLimitResult{Reached: true, Until: s.reopens()}, nil
}

// reopens is when the oldest attempt of a spent window leaves it.
func (s *Service[A]) reopens() time.Time {
	return slices.MinFunc(s.recentOpens, time.Time.Compare).Add(OpenWindow)
}

// openAttemptAvailable forgets claimed attempts older than OpenWindow and
// reports whether another fits. A clock that moved backwards keeps an attempt
// (a negative age is inside the window), so it can only delay, never widen.
func (s *Service[A]) openAttemptAvailable() bool {
	now := s.clock.Now()
	kept := s.recentOpens[:0]
	for _, at := range s.recentOpens {
		if now.Sub(at) < OpenWindow {
			kept = append(kept, at)
		}
	}
	s.recentOpens = kept
	return len(kept) < OpenBurst
}

// consumeRecovery consumes the closed origin for one recovery Open. A
// missing or consumed origin, or one that is not exactly this Open's, is
// refused; a mismatch or a later refusal does not restore it. The Settings
// connector generation is preserved across recovery; the runtime must
// change.
func (s *Service[A]) consumeRecovery(cmd OpenCommand) (*Closed[A], error) {
	if cmd.RecoveryFrom == nil {
		return nil, nil
	}
	if s.closed == nil || s.closed.Consumed {
		return nil, s.unavailable()
	}
	s.closed.Consumed = true
	origin := *s.closed
	id := s.home.Identity()
	if *cmd.RecoveryFrom != origin.Binding || cmd.Publication != origin.Publication ||
		origin.Binding.ProfileID != id.ProfileID || origin.Binding.BackendGeneration != id.BackendGeneration ||
		origin.Binding.BuildID != id.BuildID || origin.OwnerID != id.OwnerID || origin.ComputerID != id.ComputerID ||
		cmd.ConnectorGeneration != origin.Binding.ConnectorGeneration || cmd.RuntimeID == origin.Binding.RuntimeID {
		return nil, s.unavailable()
	}
	return &origin, nil
}

// currentApproval copies the approval behind the publication under its hold.
func (s *Service[A]) currentApproval(ctx context.Context, publication connector.Publication) (authority.Approval, error) {
	var approval authority.Approval
	err := s.settings.WithApproval(ctx, publication, func(value *authority.Approval) error {
		if value == nil {
			return s.unavailable()
		}
		approval = value.Clone()
		return nil
	})
	return approval, err
}

// publish runs the rest of Open under the publication gate: current approval,
// recovery reservation, the launch, the participant publication and the
// endpoint.
func (s *Service[A]) publish(ctx context.Context, cmd OpenCommand, origin *Closed[A], published *bool) (*OpenResult, error) {
	approval, err := s.currentApproval(ctx, cmd.Publication)
	if err != nil {
		return nil, err
	}
	if origin != nil {
		if err = s.reserveRecovery(ctx, origin.Recovery()); err != nil {
			return nil, err
		}
		// The exact ledger the Close named stays the owner.
		defer origin.Ledger.ReleaseRecovery()
	}
	generation, valid := connector.ParseGeneration(cmd.ConnectorGeneration)
	if !valid {
		return nil, s.unavailable()
	}
	id := s.home.Identity()
	host := repo.ConnectorHost{ProfileID: id.ProfileID, BackendGeneration: id.BackendGeneration, BuildID: id.BuildID, RuntimeID: cmd.RuntimeID,
		ConnectorGeneration: generation, LaunchDigest: cmd.LaunchDigest}
	attachment, guard := s.parts.Guard(host, cmd.Publication, connector.PublicationFence(cmd.Publication))
	challenge := ""
	if cmd.Challenge != nil {
		challenge = *cmd.Challenge
	}
	ids := make([]string, 5)
	for i := range ids {
		if ids[i], err = s.ids.NewID(); err != nil {
			guard.Close()
			return nil, err
		}
	}
	composition := s.home.Composition()
	policy, ownership := connector.LaunchPolicy(approval, composition.Write, composition.Shell)
	launch := repo.ConnectorLaunch{Host: host, Approval: approval, TurnCorrelation: ids[4],
		Admission: authority.Admission{Identity: authority.Identity{OwnerID: approval.OwnerID, SessionID: ids[0], TaskID: ids[1], TaskEpoch: 1},
			AuthorityID: ids[2], ComputerID: approval.ComputerID, ComputerGeneration: approval.Generation, Policy: policy},
		Participant: authority.ParticipantAdmission{ParticipantID: ids[3], Role: authority.Main, MutationOwnership: ownership}}
	resume, err := s.selectRetained(ctx, cmd, &launch)
	if err != nil {
		guard.Close()
		return nil, err
	}
	if cmd.Challenge != nil {
		value, valid := connector.ParseChallenge(*cmd.Challenge)
		if !valid {
			guard.Close()
			return nil, s.unavailable()
		}
		launch.VerificationChallenge = value
	}
	owner, err := s.parts.Owner(attachment, launch)
	if err != nil {
		guard.Close()
		return nil, err
	}
	if err = s.checkRecovery(ctx, origin); err != nil {
		guard.Close()
		return nil, err
	}
	// A manual Open also retires the old recovery opportunity. It still uses
	// the ordinary retained-observation route, even with an unsettled ledger.
	if origin == nil {
		s.closed = nil
	}
	// Retain the slot before the first possible publication.
	slot := s.install(SlotSpec[A]{Guard: guard, Host: host, Publication: cmd.Publication, Owner: owner, ChallengeDigest: challenge, Attachment: attachment,
		ParticipantID: launch.Participant.ParticipantID})
	*published = true
	if resume {
		// The identity now belongs to this slot: its own Close settles it.
		s.retained = nil
		err = owner.Resume(ctx)
	} else {
		err = owner.Publish(ctx)
	}
	if err != nil {
		guard.Close()
		return nil, err
	}
	// Written: every failure below is unknown.
	opened, err := s.start(ctx, cmd, origin, slot, owner, launch)
	if err != nil {
		guard.Close()
		return nil, connector.AfterPublication(err)
	}
	return &OpenResult{Opened: opened}, nil
}

// start finishes an Open after its participant was written: route, endpoint,
// launch file and reconnection, with the recovery rechecks between them. Its
// caller classifies every failure as unknown.
func (s *Service[A]) start(ctx context.Context, cmd OpenCommand, origin *Closed[A], slot *Slot[A], owner capability.ConnectorParticipant, launch repo.ConnectorLaunch) (connector.Opened, error) {
	ceiling, err := owner.ExecutionCeiling(ctx)
	if err != nil {
		return connector.Opened{}, err
	}
	codexRead, err := s.parts.Route(slot.attachment, slot, *ceiling)
	if err != nil {
		return connector.Opened{}, err
	}
	host := slot.host
	binding := connector.Binding{BuildID: host.BuildID, ProfileID: host.ProfileID, BackendGeneration: host.BackendGeneration, RuntimeID: host.RuntimeID,
		ConnectorGeneration: cmd.ConnectorGeneration}
	if err = s.checkRecovery(ctx, origin); err != nil {
		return connector.Opened{}, err
	}
	transport, err := s.parts.Start(s.lifetime, slot.attachment, binding)
	// A failed start's endpoint is still the slot's: its Close settles it.
	slot.transport = transport
	if err != nil || transport == nil {
		return connector.Opened{}, errors.Join(s.unavailable(), err)
	}
	endpoint := transport.Endpoint()
	if endpoint.Binding != binding || !s.codec.ValidEndpoint(endpoint) {
		return connector.Opened{}, s.unavailable()
	}
	slot.opened = connector.Opened{Endpoint: endpoint, AdmissionOperationID: cmd.OperationID, CodexRead: codexRead,
		Execution: connector.Execution{OwnerID: launch.Approval.OwnerID, SessionID: launch.Admission.SessionID, TaskID: launch.Admission.TaskID,
			TaskEpoch: "1", ParticipantID: launch.Participant.ParticipantID, TurnID: launch.TurnCorrelation, Generation: "1"}}
	if cmd.LifecycleRoot != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			return connector.Opened{}, err
		}
		data, err := s.codec.EncodeLaunch(slot.opened, *cmd.LifecycleRoot, *cmd.Challenge)
		if err != nil {
			return connector.Opened{}, errors.Join(s.unavailable(), err)
		}
		file, digest, err := transport.PublishLaunch(ctx, data)
		if err != nil {
			return connector.Opened{}, err
		}
		// The endpoint is reachable now: write only the two launch fields.
		slot.opened.LaunchFile, slot.opened.LaunchSHA256 = &file, &digest
		if !s.codec.ValidOpened(slot.opened) {
			return connector.Opened{}, s.unavailable()
		}
	}
	// Late settings withdrawal or request loss cannot publish a usable endpoint.
	if _, err = owner.Reconnect(ctx); err != nil {
		return connector.Opened{}, err
	}
	if err = s.checkRecovery(ctx, origin); err != nil {
		return connector.Opened{}, err
	}
	// The ledger wait ignores cancellation, so an Open the caller or a Shutdown
	// ended meanwhile must not report success.
	if err = errors.Join(ctx.Err(), s.lifetime.Err()); err != nil {
		return connector.Opened{}, err
	}
	slot.startupUncertain = false
	slot.participant = &Participant{Generation: cmd.ConnectorGeneration, Publication: slot.publication,
		Admission: launch.Admission, Identity: launch.Participant, Seal: ceiling.Participant.Clone()}
	s.parts.AttachRenewal(slot.attachment)
	s.startRenewal(slot)
	return slot.opened, nil
}

// checkRecovery rechecks a recovery Open's reserved ledger; an ordinary Open
// has nothing to check.
func (s *Service[A]) checkRecovery(ctx context.Context, origin *Closed[A]) error {
	if origin == nil {
		return nil
	}
	return s.recheckRecovery(ctx, origin.Recovery())
}
