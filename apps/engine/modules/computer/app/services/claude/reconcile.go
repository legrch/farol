package claude

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

type ReconcileCommand struct{}

// Reconcile takes a ticket before reading Settings. A slow read cannot place
// an old choice ahead of a newer one that already returned. Only the seal
// cancels this read. A departing caller cannot withdraw the saved choice.
func (s *Service) Reconcile(ctx context.Context, _ ReconcileCommand) error {
	s.mu.Lock()
	if s.sealed {
		s.mu.Unlock()
		return nil
	}
	s.issued++
	ticket := s.issued
	s.mu.Unlock()
	wanted := s.choice(s.ending)
	s.mu.Lock()
	if s.sealed || ticket < s.accepted {
		s.mu.Unlock()
		return nil
	}
	s.accepted = ticket
	idle := s.request(ctx, wanted)
	s.mu.Unlock()
	return s.wait(ctx, idle)
}

func (s *Service) choice(ctx context.Context) claude.Runtime {
	doc := s.deps.Settings.Current(ctx)
	if doc == nil {
		return claude.Runtime{}
	}

	grant := settings.Claude(doc)
	choice := savedChoice(grant)
	if !choice.Wanted {
		return choice
	}
	err := s.deps.View.WithOwnerApproval(ctx, func(_ repoport.ApprovalStatus, projected *authority.Approval) error {
		if projected != nil {
			choice.Approval = projected.Clone()
		}
		return nil
	})
	latest := s.deps.Settings.Current(ctx)
	if latest == nil {
		return claude.Runtime{}
	}
	current := settings.Claude(latest)
	if err != nil || current.Generation != grant.Generation || !current.Same(grant) {
		return savedChoice(current)
	}
	// Only this run's receipt can authorize an approval left in the Store.
	if choice.Enabled() {
		receipt, err := s.deps.Publication.Acknowledged(ctx, choice.Approval.Generation)
		if err != nil {
			return savedChoice(current)
		}
		choice.Publication = receipt
	}
	return choice
}

func savedChoice(grant claude.Grant) claude.Runtime {
	return claude.Runtime{
		Generation: grant.Generation,
		Wanted:     grant.Enabled && grant.Valid() && len(grant.Folders) > 0,
	}
}

func (s *Service) current(r *slot) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return r.retiring == nil
}

// A settings write may already have withdrawn the projection while its
// reconciliation is still waiting for the Store. Only the seal ends this read.
func (s *Service) verify(r *slot) bool {
	s.mu.Lock()
	if r.retiring != nil {
		s.mu.Unlock()
		return false
	}
	ticket := s.accepted
	s.mu.Unlock()
	now := s.choice(s.ending)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.retiring == nil && ticket == s.accepted && !r.choice.Same(now) {
		s.wanted = now
		s.retire(r)
	}
	return r.retiring == nil
}

func (s *Service) start(ctx context.Context, r *slot) string {
	d := s.deps
	seen, err := d.Lifecycle.Revision(ctx)
	if err != nil {
		return claude.CodeStartFailed
	}
	if !s.current(r) {
		return ""
	}
	intent := connector.Intent{
		BuildID:             d.BuildID,
		RuntimeID:           d.IDs.NewID(),
		ComputerGeneration:  r.choice.Approval.Generation,
		ConnectorGeneration: r.choice.Generation,
	}
	digest, err := intent.Digest()
	if err != nil {
		return claude.CodeStartFailed
	}
	request := capabilityport.StartSessionOpenParams{
		RequestID:           d.IDs.NewID(),
		OperationID:         d.IDs.NewID(),
		RuntimeID:           intent.RuntimeID,
		ComputerGeneration:  intent.ComputerGeneration,
		ConnectorGeneration: intent.ConnectorGeneration,
		IntentDigest:        digest,
	}
	if !s.verify(r) {
		return ""
	}
	opened, err := d.Session.Open(ctx, request)
	var refused *domain.OpenError
	if errors.As(err, &refused) && !refused.Unknown {
		return claude.CodeStartFailed
	}
	// The bridge keeps an unknown slot until an owner Close settles it.
	r.opened = true
	r.withdrawn = false
	r.lifecycle = true
	if err != nil {
		return claude.CodeStartUnknown
	}
	r.launch = claude.Launch{
		File:       opened.LaunchFile,
		SHA256:     opened.LaunchSHA256,
		RuntimeID:  request.RuntimeID,
		Generation: request.ConnectorGeneration,
	}
	if !s.current(r) {
		return ""
	}
	if !s.proven(r, request) {
		return claude.CodeStartFailed
	}
	if !s.verify(r) {
		return ""
	}
	if err = d.Lifecycle.Prepare(ctx, capabilityport.LifecyclePrepareParams{
		Digest: r.launch.SHA256,
		Seen:   seen,
	}); err != nil {
		return startCode(err)
	}
	if !s.verify(r) {
		return ""
	}
	if d.Commands.Admit(identity.ClaudeLocal) != nil {
		return claude.CodeStartFailed
	}
	if !s.verify(r) {
		return ""
	}
	// A Stop must be able to fence a launch while its rename is still in flight.
	s.mu.Lock()
	if r.retiring != nil {
		s.mu.Unlock()
		return ""
	}
	r.fence = make(chan struct{})
	s.mu.Unlock()
	// Even a failed rename can leave this exact launch visible.
	r.published = true
	if err = d.Pointer.Publish(ctx, r.launch); err != nil {
		return startCode(err)
	}
	s.verify(r)
	return ""
}

func startCode(err error) string {
	if failure.Of(err) == failure.Unknown {
		return claude.CodeStartUnknown
	}
	return claude.CodeStartFailed
}

func (s *Service) proven(r *slot, request capabilityport.StartSessionOpenParams) bool {
	if !r.launch.Valid() || s.deps.Root == "" {
		return false
	}
	file, err := s.deps.Entry.Load(r.launch.File)
	binding := file.Opened.Endpoint.Binding
	r.commands = file.Opened.Commands == authority.WorkspaceCommands
	return err == nil && file.SHA256 == r.launch.SHA256 && file.LifecycleRoot == s.deps.Root &&
		binding.BuildID == s.deps.BuildID && binding.RuntimeID == r.launch.RuntimeID &&
		binding.ConnectorGeneration == strconv.FormatUint(r.launch.Generation, 10) &&
		file.Opened.AdmissionOperationID == request.OperationID &&
		(file.Opened.Commands == authority.NoCommands || file.Opened.Commands == r.choice.Approval.Commands)
}
