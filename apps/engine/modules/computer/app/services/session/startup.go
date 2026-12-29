package session

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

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
func (s *Service[A]) currentApproval(ctx context.Context, publication wire.Publication) (authority.Approval, error) {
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
	host := connector.Host{ProfileID: id.ProfileID, BackendGeneration: id.BackendGeneration, BuildID: id.BuildID, RuntimeID: cmd.RuntimeID,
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
	slot := s.install(slotSpec[A]{Guard: guard, Host: host, Publication: cmd.Publication, Owner: owner, ChallengeDigest: challenge, Attachment: attachment,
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
	slot.opened = connector.Opened{Endpoint: endpoint, AdmissionOperationID: cmd.OperationID, CodexRead: codexRead,
		Execution: wire.Execution{OwnerID: launch.Approval.OwnerID, SessionID: launch.Admission.SessionID, TaskID: launch.Admission.TaskID,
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
