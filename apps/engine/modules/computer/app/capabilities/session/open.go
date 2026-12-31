package session

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// OpenCommand opens the backend lifetime's connector slot. The caller has
// already validated the request's wire shape; the caller supplies exact
// acknowledged Settings provenance, never workspaces, capabilities or
// execution IDs. LifecycleRoot is absent when nil. RecoveryFrom names the closed
// slot an automatic recovery Open replaces.
type OpenCommand struct {
	OperationID         string
	Publication         wire.Publication
	RuntimeID           string
	ConnectorGeneration string
	LaunchDigest        string
	LifecycleRoot       *string
	RecoveryFrom        *wire.Binding
}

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
func (s *Capability[A]) Open(ctx context.Context, cmd OpenCommand) (connector.Opened, error) {
	// Set right before the first possible publication, and never cleared.
	published := false
	opened, err := s.open(ctx, cmd, &published)
	if err != nil && !published {
		return connector.Opened{}, &Unpublished{cause: err}
	}
	return opened, err
}

// shaped reports a command within the limits of the values it names. A
// lifecycle root has none: the codec judges it.
func (c OpenCommand) shaped() bool {
	return c.Publication.Valid() && wire.ValidID(c.RuntimeID) && wire.ValidDecimal(c.ConnectorGeneration) &&
		connector.ValidDigest(c.LaunchDigest) &&
		(c.RecoveryFrom == nil || c.RecoveryFrom.Valid())
}

// Unpublished is the failure of an Open which published nothing: every one
// before the first possible participant publication, and no other. It says
// nothing of an earlier Open, whose slot may be what refused this one.
type Unpublished struct{ cause error }

func (e *Unpublished) Error() string { return e.cause.Error() }

func (e *Unpublished) Unwrap() error { return e.cause }

// limited refuses an Open for the number made within openWindow: only time
// helps, and Until is when the next one is admitted.
type limited struct {
	Until time.Time
	cause error
}

func (e *limited) Error() string { return e.cause.Error() }

func (e *limited) Unwrap() error { return e.cause }

// Code is the code of the refusal, which its cause does not have.
func (e *limited) Code() string { return capability.CodeStartLimit }

func (s *Capability[A]) open(ctx context.Context, cmd OpenCommand, published *bool) (connector.Opened, error) {
	if err := s.enter(ctx); err != nil {
		return connector.Opened{}, err
	}
	defer s.admission.Leave()
	// Any new admission attempt retires the prior negative presentation, even
	// when this attempt is refused before publication.
	if s.closed != nil {
		s.closed.OwnerStopped = false
	}
	origin, err := s.consumeRecovery(cmd)
	if err != nil {
		return connector.Opened{}, err
	}
	if ctx.Err() != nil || s.lifetime.Err() != nil || s.current != nil {
		return connector.Opened{}, s.unavailable()
	}
	if !s.openAttemptAvailable() {
		return connector.Opened{}, &limited{Until: s.reopens(), cause: s.unavailable()}
	}
	if s.home.Composition().Foreign {
		return connector.Opened{}, s.unavailable()
	}
	if cmd.LifecycleRoot != nil && !s.codec.ValidLifecycleRoot(*cmd.LifecycleRoot) {
		return connector.Opened{}, s.unavailable()
	}
	if err = s.root.Claim(cmd.OperationID); err != nil {
		return connector.Opened{}, err
	}
	s.recentOpens = append(s.recentOpens, s.clock.Now())
	// A genuinely new Open may follow long idle or a confirmed Close. Join the
	// same standing Settings consent before acquiring the publication gate;
	// the refresh takes that gate itself. Exact publication is checked again.
	if err = s.settings.SettingsCurrent(ctx, cmd.Publication); err != nil {
		return connector.Opened{}, err
	}
	if err = s.settings.RefreshApproval(ctx); err != nil {
		return connector.Opened{}, err
	}
	var result connector.Opened
	err = s.gate.HoldPublication(func() error {
		var err error
		result, err = s.publish(ctx, cmd, origin, published)
		return err
	})
	if err != nil {
		return connector.Opened{}, err
	}
	return result, nil
}

// consumeRecovery consumes the closed origin for one recovery Open. A
// missing or consumed origin, or one that is not exactly this Open's, is
// refused; a mismatch or a later refusal does not restore it. The Settings
// connector generation is preserved across recovery; the runtime must
// change.
func (s *Capability[A]) consumeRecovery(cmd OpenCommand) (*Closed[A], error) {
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
func (s *Capability[A]) currentApproval(ctx context.Context, publication wire.Publication) (authority.Approval, error) {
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
func (s *Capability[A]) publish(ctx context.Context, cmd OpenCommand, origin *Closed[A], published *bool) (connector.Opened, error) {
	approval, err := s.currentApproval(ctx, cmd.Publication)
	if err != nil {
		return connector.Opened{}, err
	}
	if origin != nil {
		if err = s.reserveRecovery(ctx, origin.Recovery()); err != nil {
			return connector.Opened{}, err
		}
		// The exact ledger the Close named stays the owner.
		defer origin.Ledger.ReleaseRecovery()
	}
	generation, valid := connector.ParseGeneration(cmd.ConnectorGeneration)
	if !valid {
		return connector.Opened{}, s.unavailable()
	}
	id := s.home.Identity()
	host := connector.Host{ProfileID: id.ProfileID, BackendGeneration: id.BackendGeneration, BuildID: id.BuildID, RuntimeID: cmd.RuntimeID,
		ConnectorGeneration: generation, LaunchDigest: cmd.LaunchDigest}
	attachment, guard := s.parts.Guard(host, cmd.Publication, connector.PublicationFence(cmd.Publication))
	ids := make([]string, 5)
	for i := range ids {
		if ids[i], err = s.ids.NewID(); err != nil {
			guard.Close()
			return connector.Opened{}, err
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
		return connector.Opened{}, err
	}
	owner, err := s.parts.Owner(attachment, launch)
	if err != nil {
		guard.Close()
		return connector.Opened{}, err
	}
	if err = s.checkRecovery(ctx, origin); err != nil {
		guard.Close()
		return connector.Opened{}, err
	}
	// A manual Open also retires the old recovery opportunity. It still uses
	// the ordinary retained-observation route, even with an unsettled ledger.
	if origin == nil {
		s.closed = nil
	}
	// Retain the slot before the first possible publication.
	slot := s.install(slotSpec[A]{Guard: guard, Host: host, Publication: cmd.Publication, Owner: owner, Attachment: attachment,
		ParticipantID: launch.Participant.ParticipantID})
	*published = true
	var prior *background
	if resume {
		prior = s.retained.background
		// The identity now belongs to this slot: its own Close settles it.
		s.retained = nil
		err = owner.Resume(ctx)
	} else {
		err = owner.Publish(ctx)
	}
	if err != nil {
		prior.close()
		guard.Close()
		return connector.Opened{}, err
	}
	// Written: every failure below is unknown.
	opened, err := s.start(ctx, cmd, origin, slot, owner, launch, composition.ShellRefusal, prior)
	if err != nil {
		prior.close()
		guard.Close()
		return connector.Opened{}, connector.AfterPublication(err)
	}
	return opened, nil
}

// start finishes an Open after its participant was written: route, endpoint,
// launch file and reconnection, with the recovery rechecks between them. Its
// caller classifies every failure as unknown.
func (s *Capability[A]) start(ctx context.Context, cmd OpenCommand, origin *Closed[A], slot *Slot[A], owner capability.ConnectorParticipant, launch repo.ConnectorLaunch, reason process.NativeRefusalReason, prior *background) (connector.Opened, error) {
	ceiling, err := owner.ExecutionCeiling(ctx)
	if err != nil {
		return connector.Opened{}, err
	}
	// Start handlers can check the command form as soon as the socket opens.
	// Publish this field before routing and never replace the whole report.
	slot.opened.Commands = ceiling.Participant.Grant.Commands
	if err := s.parts.Route(slot.attachment, slot, *ceiling); err != nil {
		return connector.Opened{}, err
	}
	host := slot.host
	binding := wire.Binding{BuildID: host.BuildID, ProfileID: host.ProfileID, BackendGeneration: host.BackendGeneration, RuntimeID: host.RuntimeID,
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
	slot.opened.Endpoint, slot.opened.AdmissionOperationID = endpoint, cmd.OperationID
	slot.opened.Execution = wire.Execution{OwnerID: launch.Approval.OwnerID, SessionID: launch.Admission.SessionID, TaskID: launch.Admission.TaskID,
		TaskEpoch: "1", ParticipantID: launch.Participant.ParticipantID, TurnID: launch.TurnCorrelation, Generation: "1"}
	if launch.Approval.Commands == authority.WorkspaceCommands && launch.Admission.Policy.Commands == authority.NoCommands {
		word := string(process.ParseNativeRefusalReason(string(reason)))
		slot.opened.ShellRefusal = &word
	}
	if cmd.LifecycleRoot != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			return connector.Opened{}, err
		}
		data, err := s.codec.EncodeLaunch(slot.opened, *cmd.LifecycleRoot)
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
	background, err := s.join(slot, *ceiling, prior)
	if err != nil {
		return connector.Opened{}, err
	}
	slot.startupUncertain = false
	slot.participant = &participant{background: background, Generation: cmd.ConnectorGeneration, Publication: slot.publication,
		Admission: launch.Admission, Identity: launch.Participant, Seal: ceiling.Participant.Clone()}
	s.parts.AttachRenewal(slot.attachment)
	s.startRenewal(slot)
	return slot.opened, nil
}

// checkRecovery rechecks a recovery Open's reserved ledger; an ordinary Open
// has nothing to check.
func (s *Capability[A]) checkRecovery(ctx context.Context, origin *Closed[A]) error {
	if origin == nil {
		return nil
	}
	return s.recheckRecovery(ctx, origin.Recovery())
}

// selectRetained decides, before the owner is constructed, whether this Open
// resumes the retained participant. On a match it rewrites launch to the
// retained identity; the turn correlation stays fresh. A retained participant
// that is no longer live is forgotten. A live one of another generation is
// revoked once before a new admission. An unacknowledged revocation is kept and
// refuses this Open; the participant is not resumed again. A later Open reads
// the journal: it forgets a participant which is no longer live, and asks one
// revocation more for one which still is, since that read proves that nothing
// has revoked it. A failed liveness read refuses this Open and keeps the
// participant.
func (s *Capability[A]) selectRetained(ctx context.Context, cmd OpenCommand, launch *repo.ConnectorLaunch) (bool, error) {
	if s.retained == nil {
		return false, nil
	}
	r := *s.retained
	live := false
	if err := s.journal.WithSnapshot(ctx, r.Seal.ParticipantID, func(v port.AccessSnapshot) error {
		live = v.Participant != nil && authority.SameParticipantCeiling(*v.Participant, r.Seal)
		return nil
	}); err != nil {
		return false, err
	}
	if !live {
		r.background.close()
		s.retained = nil
		return false, nil
	}
	candidate := *launch
	candidate.Admission.Identity, candidate.Admission.AuthorityID = r.Admission.Identity, r.Admission.AuthorityID
	candidate.Participant.ParticipantID = r.Identity.ParticipantID
	if r.revokeErr == nil && cmd.ConnectorGeneration == r.Generation && cmd.Publication == r.Publication {
		if g, err := authority.Derive(candidate.Approval, candidate.Admission, s.clock.Now()); err == nil {
			if p, err := authority.Create(*g, candidate.Participant); err == nil && authority.SameParticipantCeiling(*p, r.Seal) {
				*launch = candidate
				return true, nil
			}
		}
	}
	r.background.close()
	if err := s.root.WithdrawConnector(ctx, r.Seal.ParticipantID); err != nil {
		s.retained.revokeErr = err
		return false, err
	}
	s.retained = nil
	return false, nil
}

// renewalPeriod paces the proactive approval renewal of a started slot.
// Wall-clock expiry is rechecked on every new request after wake; the poll is
// only proactive coverage.
const renewalPeriod = time.Minute

// startRenewal runs the slot's proactive renewal: one bounded attempt per
// renewalPeriod tick until the slot's Close or the backend lifetime ends it.
// A failed attempt ends the renewal; it never retries an effect.
func (s *Capability[A]) startRenewal(slot *Slot[A]) {
	ticks, stop := s.timers.Ticker(renewalPeriod)
	s.runRenewal(slot, func(ctx context.Context) {
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case _, open := <-ticks:
				if !open || s.parts.Renew(ctx, slot.attachment) != nil {
					return
				}
			}
		}
	})
}

// runRenewal runs a slot's renewal in its own goroutine under a context of
// the backend lifetime. The slot's Close cancels it and waits for it to
// return; Shutdown does through that Close.
func (s *Capability[A]) runRenewal(slot *Slot[A], run func(context.Context)) {
	ctx, cancel := context.WithCancel(s.lifetime)
	done := make(chan struct{})
	slot.renewalCancel, slot.renewalDone = cancel, done
	go func() {
		defer close(done)
		run(ctx)
	}()
}

// join runs after Reconnect and the final recovery checks. A resumed slot
// must match both the original configuration and the entire policy.
func (s *Capability[A]) join(slot *Slot[A], ceiling connector.ExecutionCeiling, prior *background) (*background, error) {
	if prior != nil {
		if prior.host.ConnectionID() != slot.host.ConnectionID() || !authority.SameParticipantCeiling(prior.seal, ceiling.Participant) || !authority.SameApprovalPolicy(prior.approval, ceiling.Approval) {
			return nil, s.unavailable()
		}
		return prior, nil
	}
	if ceiling.Participant.Grant.Commands != authority.FullCommands {
		return nil, nil
	}
	_, revoke := s.parts.Guard(slot.host, slot.publication, connector.PublicationFence(slot.publication))
	guard, ok := revoke.(capability.CurrentConnectorGuard)
	if !ok {
		if revoke != nil {
			revoke.Close()
		}
		return nil, s.unavailable()
	}
	return &background{host: slot.host, seal: ceiling.Participant.Clone(), approval: ceiling.Approval.Clone(), journal: s.journal, guard: guard, revoke: revoke, clock: s.clock}, nil
}

// reserveRecovery reserves the closed slot's ledger for one recovery Open
// while consent is current and the ledger is settled.
func (s *Capability[A]) reserveRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
	if !s.recoveryAuthority(ctx, origin) {
		return s.unavailable()
	}
	current, original := s.originalLedger(origin)
	if !original {
		return s.unavailable()
	}
	if reserved, err := current.ReserveRecovery(ctx); err != nil || !reserved {
		return s.unavailable()
	}
	return nil
}

// recheckRecovery rechecks that the reserved ledger is still settled.
func (s *Capability[A]) recheckRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
	if s.recoveryDisposition(ctx, origin, true) != string(ledger.SettledLedger) {
		return s.unavailable()
	}
	return nil
}
