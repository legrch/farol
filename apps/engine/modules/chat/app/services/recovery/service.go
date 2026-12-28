package recovery

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// Dependencies are the Chat-owned ports of the closed-profile empty recovery.
type Dependencies struct {
	Profiles    client.RecoveryProfiles
	Namespaces  client.RecoveryNamespaces
	Journals    repo.RecoveryJournals
	Archive     store.RecoveryArchive
	Stores      repo.RecoveryStores
	Retirement  capability.RecoveryRetirement
	Handoffs    capability.RecoveryHandoffs
	Interrupted capability.InterruptedRecoveryPlanner
	Records     capability.EmptyRecoveryRecordValidator
	// Computers reaches Computer only through its published closed inspections.
	Computers peer.ComputerInspection
	// ValidID is the desktop wire's identifier rule.
	ValidID func(string) bool
	// BuildID is the running build; a selection must name it.
	BuildID string
}

// Service owns the sequences of the empty-profile recovery commands:
// admission, the held claims and their rechecks, preservation, publication,
// the host acknowledgement and settlement.
type Service struct{ deps Dependencies }

// New returns the empty recovery service over its ports.
func New(deps Dependencies) *Service { return &Service{deps: deps} }

// InspectCommand selects one read-only inspection. Visit runs inside every
// held claim, between two complete rechecks.
type InspectCommand struct {
	Input recovery.EmptyRecoveryInput
	Visit func(recovery.EmptyRecoveryInspection) error
}

// InspectResult reports a completed inspection; the observation went to Visit.
type InspectResult struct{}

// Inspect makes one composite READ-ONLY observation, not process-closure or
// maintenance authorization. Exact locks stay held in access -> handoff ->
// lifecycle -> results -> mutation order through the visitor and every final
// recheck. A full fixed namespace inventory is mandatory; empty snapshots
// alone are insufficient.
func (s *Service) Inspect(ctx context.Context, cmd InspectCommand) (*InspectResult, error) {
	if cmd.Visit == nil {
		return nil, recovery.EmptyRefused
	}
	if err := s.withClaims(ctx, cmd.Input, func(v recovery.EmptyRecoveryInspection, _ *claims) error { return cmd.Visit(v) }); err != nil {
		return nil, err
	}
	return &InspectResult{}, nil
}

// Only trusted maintenance receives the retained claims. Ordinary inspection
// exposes observations only and always rechecks the original paths.
type claims struct {
	h         repo.RecoveryHandoffClaim
	l         repo.RecoveryLifecycleClaim
	r         repo.RecoveryResultsClaim
	preserved *store.RecoveryPreservation
}

func (s *Service) admitted(in recovery.EmptyRecoveryInput) bool {
	root := in.Profile.Root
	path := s.deps.Profiles.ValidPath(root)
	return recovery.Admission{InstalledPreserved: in.InstalledPreserved, InstalledEmpty: in.InstalledEmpty, UnacknowledgedDev: in.UnacknowledgedDev, Interrupted: in.Interrupted != nil, ColdRestart: in.ColdRestartBeforeBootSession != "", Mutations: len(in.Mutations), Preserved: len(in.Preserved), DevRoot: path && recovery.DevRoot(root), InstalledRoot: path && recovery.InstalledRoot(root)}.Admitted()
}

func (s *Service) withClaims(ctx context.Context, in recovery.EmptyRecoveryInput, visit func(recovery.EmptyRecoveryInspection, *claims) error) (resultErr error) {
	if !s.admitted(in) {
		return recovery.EmptyRefused
	}
	if ctx == nil || ctx.Err() != nil || visit == nil || !s.deps.Profiles.Valid(in.Profile) || !s.deps.ValidID(in.OwnerID) || !s.deps.ValidID(in.ComputerID) || in.Selection.BuildID != s.deps.BuildID || in.Selection.Current.ProfileID != in.Profile.ProfileID || in.Selection.Current.ParentRoot.Device != in.Profile.Device || in.Selection.Current.ParentRoot.Inode != in.Profile.Inode {
		return recovery.EmptyRefused
	}
	qualified, err := s.deps.Profiles.Qualify(in.Profile)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, qualified.Close()) }()
	computer, chat, err := qualified.Roots()
	if err != nil {
		return err
	}
	task, err := qualified.TaskRoot()
	if err != nil {
		return err
	}
	chatIdentity := domainjournal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	if chatIdentity != in.Selection.Current.ChatRoot {
		return recovery.EmptyRefused
	}
	scope := domainjournal.Scope{ProfileID: in.Profile.ProfileID, BackendGeneration: in.Selection.Current.BackendGeneration}
	computers := s.deps.Computers
	return s.deps.Namespaces.WithTask(ctx, task, func() error {
		return computers.InspectAccess(ctx, computer.Path, recovery.ComputerAccessBinding{ProfileID: in.Profile.ProfileID, OwnerID: in.OwnerID, ComputerID: in.ComputerID}, in.AccessDigest, func(access recovery.ComputerAccessInspection) (resultErr error) {
			interrupted := in.Interrupted != nil
			h, err := s.deps.Journals.Handoff(ctx, in.Profile, chat, scope, interrupted)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, h.Close()) }()
			l, err := s.deps.Journals.Lifecycle(ctx, chat, scope, interrupted)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, l.Close()) }()
			r, err := s.deps.Journals.Results(ctx, chat, scope)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, r.Close()) }()
			held := &claims{h: h, l: l, r: r}
			hv, err := h.Observation()
			if err != nil {
				return err
			}
			lv, err := l.Observation()
			if err != nil {
				return err
			}
			rv, err := r.Observation()
			if err != nil {
				return err
			}
			if hv.Head == nil {
				return recovery.EmptyRefused
			}
			observation := recovery.EmptyRecoveryObservation{Head: *hv.Head, Scope: lv.Scope, Root: lv.Root, LifecycleDigest: lv.SnapshotDigest, Incarnations: lv.Incarnations, ResultsRoot: rv.Root, ResultsStorageRoot: rv.StorageRoot, ResultCount: rv.ResultCount, RetirementPresent: lv.Retirement != nil}
			var plan *recovery.EmptyRecoveryPlan
			if in.Interrupted == nil {
				plan, err = recovery.SelectEmpty(in.Selection, observation, s.deps.Records)
			} else {
				plan, err = s.deps.Interrupted.Select(recovery.InterruptedRetirementSelection{EmptyRecoverySelection: in.Selection, OriginalHandoffID: in.Interrupted.OriginalHandoffID, ExpectedACKDigest: in.Interrupted.ExpectedACKDigest}, recovery.InterruptedRetirementObservation{EmptyRecoveryObservation: observation, Retirement: lv.Retirement}, s.deps.Records)
			}
			if err != nil {
				return err
			}
			verify := func() error {
				if ctx.Err() != nil {
					return recovery.EmptyRefused
				}
				if held.preserved != nil {
					return s.deps.Archive.Verify(ctx, in.Profile, computer, task, held.preserved)
				}
				c, ch, e := qualified.Roots()
				if e != nil || c != computer || ch != chat {
					return recovery.EmptyRefused
				}
				t, e := qualified.TaskRoot()
				if e != nil || t != task {
					return recovery.EmptyRefused
				}
				if e = errors.Join(h.Verify(), l.Verify(), r.Verify()); e != nil {
					return e
				}
				return s.deps.Namespaces.Namespaces(ctx, computer, chat, task, hv.Steps)
			}
			if err := verify(); err != nil {
				return err
			}
			root := recovery.ComputerRoot{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID}
			selection := peer.ComputerSelection{OwnerID: in.OwnerID, ProfileID: in.Profile.ProfileID, ComputerID: in.ComputerID}
			deliver := func(v recovery.EmptyRecoveryInspection) error {
				if err := verify(); err != nil {
					return err
				}
				v.Plan, v.Computer, v.Chat, v.Task, v.Access, v.HandoffSteps = *plan, computer, chat, task, access, hv.Steps
				callbackErr := visit(v, held)
				return errors.Join(callbackErr, verify())
			}
			if in.InstalledPreserved {
				// A pinned before-boot session selects the machine-restart variant.
				return computers.InspectPreserved(ctx, root, selection, in.Preserved, in.ColdRestartBeforeBootSession, func(retained recovery.ComputerPreservedInspection) error {
					return deliver(recovery.EmptyRecoveryInspection{PreservedRetained: &retained})
				})
			}
			if in.InstalledEmpty {
				return computers.InspectClosedEmpty(ctx, root, func(retained recovery.ComputerEmptyInspection) error {
					return deliver(recovery.EmptyRecoveryInspection{EmptyRetained: &retained})
				})
			}
			// Explicit Dev recovery reuses the same exact known five-result guard.
			// Ordinary exact-two Completed qualification is unchanged.
			if in.Interrupted != nil || in.UnacknowledgedDev {
				return computers.InspectInterrupted(ctx, root, selection, in.Mutations, func(retained recovery.ComputerInterruptedInspection) error {
					return deliver(recovery.EmptyRecoveryInspection{InterruptedRetained: &retained})
				})
			}
			return computers.InspectSettled(ctx, root, selection, in.Mutations, func(retained recovery.ComputerSettledInspection) error {
				return deliver(recovery.EmptyRecoveryInspection{Retained: retained})
			})
		})
	})
}
