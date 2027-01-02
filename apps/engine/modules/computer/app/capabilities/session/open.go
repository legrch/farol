package session

import (
	"context"
	"errors"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Open opens this client's slot. Without a policy it refuses before admission.
//
// Before the first possible participant publication every failure is a
// refusal, told as UnpublishedError: the admitted attempt first retires the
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
func (s *Capability[A]) Open(ctx context.Context, cmd connector.OpenCommand) (connector.Opened, error) {
	// Set right before the first possible publication, and never cleared.
	published := false
	opened, err := s.open(ctx, cmd, &published)
	if err != nil && !published {
		return connector.Opened{}, &domain.UnpublishedError{Cause: err}
	}
	return opened, err
}

// limited refuses an Open for the number made within openWindow: only time
// helps, and Until is when the next one is admitted.
type limited struct {
	Until time.Time
	cause error
}

func (e *limited) Error() string {
	return e.cause.Error()
}

func (e *limited) Unwrap() error { return e.cause }

// Code is the code of the refusal, which its cause does not have.
func (e *limited) Code() string { return capabilityport.CodeStartLimit }

func (s *Capability[A]) open(ctx context.Context, cmd connector.OpenCommand, published *bool) (connector.Opened, error) {
	if err := s.enter(ctx); err != nil {
		return connector.Opened{}, err
	}
	defer s.admission.Leave()
	// Any new admission attempt retires the prior negative presentation, even
	// when this attempt is refused before publication.
	if s.closed != nil {
		s.closed.ownerStopped = false
	}
	origin, err := s.consumeRecovery(cmd)
	if err != nil {
		return connector.Opened{}, err
	}
	if ctx.Err() != nil || s.lifetime.Err() != nil || s.current != nil {
		return connector.Opened{}, workspace.Unavailable()
	}
	if !s.openAttemptAvailable() {
		return connector.Opened{}, &limited{
			Until: s.reopens(),
			cause: workspace.Unavailable(),
		}
	}
	if s.home.Composition().Foreign {
		return connector.Opened{}, workspace.Unavailable()
	}
	if cmd.LifecycleRoot != nil && !s.codec.ValidLifecycleRoot(*cmd.LifecycleRoot) {
		return connector.Opened{}, workspace.Unavailable()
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

// currentApproval copies the approval behind the publication under its hold.
func (s *Capability[A]) currentApproval(ctx context.Context, publication identity.Publication) (authority.Approval, error) {
	var approval authority.Approval
	err := s.settings.WithApproval(ctx, capabilityport.WithApprovalParams{
		Publication: publication,
		Inspect: func(value *authority.Approval) error {
			if value == nil {
				return workspace.Unavailable()
			}
			approval = value.Clone()
			return nil
		},
	})
	return approval, err
}

// publish runs the rest of Open under the publication gate: current approval,
// recovery reservation, the launch, the participant publication and the
// endpoint.
func (s *Capability[A]) publish(ctx context.Context, cmd connector.OpenCommand, origin *closedSlot[A], published *bool) (connector.Opened, error) {
	approval, err := s.currentApproval(ctx, cmd.Publication)
	if err != nil {
		return connector.Opened{}, err
	}
	if origin != nil {
		if !authority.SameApprovalPolicy(origin.approval, approval) {
			return connector.Opened{}, workspace.Unavailable()
		}
		if err = s.reserveRecovery(ctx, origin.recovery()); err != nil {
			return connector.Opened{}, err
		}
		// The exact ledger the Close named stays the owner.
		defer origin.ledger.ReleaseRecovery(s.client)
	}
	generation, valid := connector.ParseGeneration(cmd.ConnectorGeneration)
	if !valid {
		return connector.Opened{}, workspace.Unavailable()
	}
	id := s.home.Identity()
	host := connector.Host{
		Client:              s.client,
		ProfileID:           id.ProfileID,
		BackendGeneration:   id.BackendGeneration,
		BuildID:             id.BuildID,
		RuntimeID:           cmd.RuntimeID,
		ConnectorGeneration: generation,
		LaunchDigest:        cmd.LaunchDigest,
	}
	guarded := s.parts.Guard(capabilityport.GuardParams{
		Host:        host,
		Publication: cmd.Publication,
		Fence:       connector.PublicationFence(cmd.Publication),
	})
	ids := make([]string, 5)
	for i := range ids {
		if ids[i], err = s.ids.NewID(); err != nil {
			guarded.Revocation.Close()
			return connector.Opened{}, err
		}
	}
	composition := s.home.Composition()
	policy, ownership := connector.LaunchPolicy(approval, composition.Write, composition.Shell)
	launch := capabilityport.ConnectorLaunch{
		Host:            host,
		Approval:        approval,
		TurnCorrelation: ids[4],
		Admission: authority.Admission{
			Identity: authority.Identity{
				OwnerID:   approval.OwnerID,
				SessionID: ids[0],
				TaskID:    ids[1],
				TaskEpoch: 1,
			},
			AuthorityID:        ids[2],
			ComputerID:         approval.ComputerID,
			ComputerGeneration: approval.Generation,
			Policy:             policy,
		},
		Participant: authority.ParticipantAdmission{
			ParticipantID:     ids[3],
			Role:              authority.Main,
			MutationOwnership: ownership,
		},
	}
	resume, err := s.selectRetained(ctx, cmd, &launch)
	if err != nil {
		guarded.Revocation.Close()
		return connector.Opened{}, err
	}
	owner, err := s.parts.Owner(capabilityport.OwnerParams[A]{
		Attachment: guarded.Attachment,
		Launch:     launch,
	})
	if err != nil {
		guarded.Revocation.Close()
		return connector.Opened{}, err
	}
	if err = s.checkRecovery(ctx, origin); err != nil {
		guarded.Revocation.Close()
		return connector.Opened{}, err
	}
	// A manual Open also retires the old recovery opportunity. It still uses
	// the ordinary retained-observation route, even with an unsettled ledger.
	if origin == nil {
		s.closed = nil
	}
	// Retain the slot before the first possible publication.
	slot := s.install(slotSpec[A]{
		Guard:         guarded.Revocation,
		Host:          host,
		Publication:   cmd.Publication,
		Owner:         owner,
		Attachment:    guarded.Attachment,
		ParticipantID: launch.Participant.ParticipantID,
	})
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
		guarded.Revocation.Close()
		return connector.Opened{}, err
	}
	// Written: every failure below is unknown.
	opened, err := s.start(ctx, cmd, origin, slot, owner, launch, composition.ShellRefusal, prior)
	if err != nil {
		prior.close()
		guarded.Revocation.Close()
		return connector.Opened{}, connector.AfterPublication(err)
	}
	return opened, nil
}

// start finishes an Open after its participant was written: route, endpoint,
// launch file and reconnection, with the recovery rechecks between them. Its
// caller classifies every failure as unknown.
func (s *Capability[A]) start(ctx context.Context, cmd connector.OpenCommand, origin *closedSlot[A], slot *Slot[A], owner capabilityport.ConnectorParticipant, launch capabilityport.ConnectorLaunch, reason domain.NativeRefusalReason, prior *background) (connector.Opened, error) {
	ceiling, err := owner.ExecutionCeiling(ctx)
	if err != nil {
		return connector.Opened{}, err
	}
	// Start handlers can check the command form as soon as the socket opens.
	// Publish this field before routing and never replace the whole report.
	slot.opened.Commands = ceiling.Participant.Grant.Commands
	if err := s.parts.Route(capabilityport.RouteParams[A, *Slot[A]]{
		Attachment: slot.attachment,
		Slot:       slot,
		Ceiling:    *ceiling,
	}); err != nil {
		return connector.Opened{}, err
	}
	host := slot.host
	binding := identity.Binding{
		BuildID:             host.BuildID,
		ProfileID:           host.ProfileID,
		BackendGeneration:   host.BackendGeneration,
		RuntimeID:           host.RuntimeID,
		ConnectorGeneration: cmd.ConnectorGeneration,
	}
	if err = s.checkRecovery(ctx, origin); err != nil {
		return connector.Opened{}, err
	}
	transport, err := s.parts.Start(s.lifetime, capabilityport.ConnectorStartParams[A]{
		Attachment: slot.attachment,
		Binding:    binding,
	})
	// A failed start's endpoint is still the slot's: its Close settles it.
	slot.transport = transport
	if err != nil || transport == nil {
		return connector.Opened{}, errors.Join(workspace.Unavailable(), err)
	}
	endpoint := transport.Endpoint()
	if endpoint.Binding != binding || !s.codec.ValidEndpoint(endpoint) {
		return connector.Opened{}, workspace.Unavailable()
	}
	slot.opened.Endpoint, slot.opened.AdmissionOperationID = endpoint, cmd.OperationID
	slot.opened.Execution = identity.Execution{
		OwnerID:       launch.Approval.OwnerID,
		SessionID:     launch.Admission.SessionID,
		TaskID:        launch.Admission.TaskID,
		TaskEpoch:     "1",
		ParticipantID: launch.Participant.ParticipantID,
		TurnID:        launch.TurnCorrelation,
		Generation:    "1",
	}
	if launch.Approval.Commands == authority.WorkspaceCommands && launch.Admission.Policy.Commands == authority.NoCommands {
		word := string(domain.ParseNativeRefusalReason(string(reason)))
		slot.opened.ShellRefusal = &word
	}
	if cmd.LifecycleRoot != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			return connector.Opened{}, err
		}
		data, err := s.codec.EncodeLaunch(clientport.EncodeLaunchParams{
			Opened:        slot.opened,
			LifecycleRoot: *cmd.LifecycleRoot,
		})
		if err != nil {
			return connector.Opened{}, errors.Join(workspace.Unavailable(), err)
		}
		launch, err := transport.PublishLaunch(ctx, data)
		if err != nil {
			return connector.Opened{}, err
		}
		// The endpoint is reachable now: write only the two launch fields.
		slot.opened.LaunchFile, slot.opened.LaunchSHA256 = &launch.File, &launch.Digest
		if !s.codec.ValidOpened(slot.opened) {
			return connector.Opened{}, workspace.Unavailable()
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
	slot.participant = &participant{
		Client:      slot.host.Client,
		background:  background,
		Generation:  cmd.ConnectorGeneration,
		Publication: slot.publication,
		Approval:    launch.Approval.Clone(),
		Admission:   launch.Admission,
		Identity:    launch.Participant,
		Seal:        ceiling.Participant.Clone(),
	}
	s.parts.AttachRenewal(slot.attachment)
	s.startRenewal(slot)
	return slot.opened, nil
}
