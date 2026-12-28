// Package preservation owns the sequences of the preserved-profile recovery
// commands: discovery and observation of a closed profile's original Chat
// under every held claim, and the trusted preparation that preserves that
// Chat, retires a fresh empty generation and acknowledges its handoff.
package preservation

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// Dependencies are the Chat-owned ports of the preserved-profile recovery.
type Dependencies struct {
	Profiles   client.RecoveryProfiles
	Namespaces client.RecoveryNamespaces
	Journals   repo.PreservedJournals
	Inventory  store.PreservedInventory
	Archive    store.PreservedArchive
	Stores     repo.RecoveryStores
	Retirement capability.RecoveryRetirement
	Handoffs   capability.RecoveryHandoffs
	Empty      capability.EmptyRecoveryPlanner
	Records    capability.EmptyRecoveryRecordValidator
	// Policy selects the archive metadata of nonempty and retired history.
	Policy capability.ArchivePolicy
	// Computers reaches Computer only through its published closed inspections.
	Computers peer.ComputerInspection
	// ValidID is the desktop wire's identifier rule.
	ValidID func(string) bool
	// BuildID is the running build; a selection must name it.
	BuildID string
	// Now is the clock every original budget is compared against.
	Now func() time.Time
}

// Service owns the preserved-profile recovery sequences.
type Service struct{ deps Dependencies }

// New returns the preservation service over its ports.
func New(deps Dependencies) *Service { return &Service{deps: deps} }

// The handles never leave the service. Pure diagnostic visitors see only
// copied observations. The trusted preparation may record its fully verified
// physical archive after the exclusive rename; original path checks cannot be
// falsely claimed to pass after relocation.
type claims struct {
	h              repo.PreservedHandoffClaim
	l              repo.PreservedLifecycleClaim
	r              repo.PreservedResultsClaim
	preserved      *store.RecoveryPreservation
	effectsStarted bool
	ctx            context.Context
	inventory      store.PreservedSnapshot
}

func (c *claims) verifyInventory(preserved *store.RecoveryPreservation) error {
	if c.inventory == nil {
		return handoff.Refused
	}
	return c.inventory.Verify(c.ctx, preserved)
}

func (c *claims) verifyOriginal() error {
	if c == nil || c.h == nil || c.l == nil || c.r == nil {
		return recovery.Refused
	}
	return errors.Join(c.h.Verify(), c.l.Verify(), c.r.Verify(), c.verifyInventory(nil))
}

// Every operation is Dev-only maintenance: a profile outside the Dev
// namespace is refused, like any other invalid selection, before its
// qualification or any other effect. The commands check the same namespace
// before they read a selection.

// Retain the complete task namespace and exact access -> handoff -> lifecycle
// -> results -> mutation lock order. All canonical scanners and original
// policies remain owned by their repositories. This observation supplies no
// maintenance or process authority; the initiating native host must own those
// separately.
func (s *Service) retain(ctx context.Context, in recovery.PreservedRecoveryInput, discover bool, visit func(recovery.PreservedRecoveryInspection, *claims) error) (resultErr error) {
	if ctx == nil || visit == nil {
		return recovery.Refused
	}
	var err error
	ctx, err = Bind(ctx, s.deps.Now)
	if err != nil {
		return err
	}
	in.Mutations = append([]recovery.ComputerOwnerRecord(nil), in.Mutations...)
	if ctx.Err() != nil || !s.deps.Profiles.Valid(in.Profile) || !recovery.DevRoot(in.Profile.Root) || !s.deps.ValidID(in.OwnerID) || !s.deps.ValidID(in.ComputerID) || in.Selection.BuildID != s.deps.BuildID || in.Selection.Current.Scope.ProfileID != in.Profile.ProfileID || !s.deps.ValidID(in.Selection.Current.Scope.BackendGeneration) || len(in.Mutations) > recovery.PreservedMutations {
		return recovery.Refused
	}
	qualified, err := s.deps.Profiles.Qualify(in.Profile)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, qualified.Close())
		if ctx.Err() != nil {
			resultErr = errors.Join(resultErr, recovery.Refused)
		}
	}()
	computer, chat, err := qualified.Roots()
	if err != nil {
		return err
	}
	task, err := qualified.TaskRoot()
	if err != nil {
		return err
	}
	identity := domainjournal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	parent := domainjournal.Root{Device: in.Profile.Device, Inode: in.Profile.Inode, OwnerUID: chat.OwnerUID}
	if identity != in.Selection.Current.ChatRoot || parent != in.Selection.Current.ParentRoot {
		return recovery.Refused
	}
	scope := in.Selection.Current.Scope
	computers := s.deps.Computers
	return s.deps.Namespaces.WithTask(ctx, task, func() error {
		return computers.InspectAccess(ctx, computer.Path, recovery.ComputerAccessBinding{ProfileID: in.Profile.ProfileID, OwnerID: in.OwnerID, ComputerID: in.ComputerID}, in.AccessDigest, func(access recovery.ComputerAccessInspection) (resultErr error) {
			h, err := s.deps.Journals.Handoff(ctx, in.Profile, chat, scope)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, h.Close()) }()
			l, err := s.deps.Journals.Lifecycle(ctx, chat, scope)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, l.Close()) }()
			r, err := s.deps.Journals.Results(ctx, chat, scope)
			if err != nil {
				return err
			}
			defer func() { resultErr = errors.Join(resultErr, r.Close()) }()
			held := &claims{h: h, l: l, r: r, ctx: ctx}
			hv, err := h.Observation()
			if err != nil {
				return err
			}
			lv, err := l.Observation()
			if err != nil || lv == nil {
				return errors.Join(err, recovery.Refused)
			}
			rv, err := r.Observation()
			if err != nil {
				return err
			}
			if hv.Scope != scope || lv.Scope != scope || rv.Scope != scope || lv.Root != identity {
				return recovery.Refused
			}
			held.inventory, err = s.deps.Inventory.Capture(ctx, in.Profile, in.Selection.OperationID, chat)
			if err != nil {
				return err
			}
			steps := hv.Steps
			observation := store.PreservedRecoveryObservation{Scope: lv.Scope, ParentRoot: hv.ParentRoot, ChatRoot: hv.ChatRoot, ResultsRoot: rv.Root, ResultsStorageRoot: rv.StorageRoot, HandoffDigest: hv.HeadDigest, LifecycleDigest: lv.SnapshotDigest, ResultsDigest: rv.SnapshotDigest, HandoffSteps: steps, WriteCount: lv.WriteCount, TurnCount: lv.TurnCount, PlanCount: lv.PlanCount, ResultCount: rv.ResultCount, Incarnations: lv.Incarnations, RetirementPresent: lv.Retirement != nil, ResultsUnresolved: rv.Unresolved}
			if discover {
				in.Selection.HandoffDigest = hv.HeadDigest
				in.Selection.LifecycleDigest = lv.SnapshotDigest
				in.Selection.ResultsDigest = rv.SnapshotDigest
			}
			var retired *capability.RecordedEmptyRetirement
			if lv.Retirement != nil {
				retired = &capability.RecordedEmptyRetirement{PreviousRevision: lv.Retirement.PreviousRevision, Revision: lv.Retirement.Revision, TurnCount: lv.Retirement.TurnCount}
			}
			plan, err := Select(in.Selection, observation, hv.EmptyHead, retired, s.deps.Records, s.deps.Empty, s.deps.Policy)
			if err != nil {
				return err
			}
			verify := func() error {
				if ctx.Err() != nil {
					return recovery.Refused
				}
				if held.preserved != nil {
					err := errors.Join(s.deps.Archive.Verify(ctx, in.Profile, computer, task, held.preserved), held.verifyInventory(held.preserved))
					if err != nil || ctx.Err() != nil {
						return errors.Join(err, recovery.Refused)
					}
					return nil
				}
				currentComputer, currentChat, err := qualified.Roots()
				currentTask, taskErr := qualified.TaskRoot()
				if err != nil || taskErr != nil || currentComputer != computer || currentChat != chat || currentTask != task {
					return recovery.Refused
				}
				if err := held.verifyOriginal(); err != nil {
					return err
				}
				if err := s.deps.Inventory.Namespaces(ctx, computer, chat, task, steps); err != nil {
					return err
				}
				if ctx.Err() != nil {
					return recovery.Refused
				}
				return nil
			}
			if err := verify(); err != nil {
				return err
			}
			value := recovery.PreservedRecoveryInspection{Plan: *plan, Computer: computer, Chat: chat, Task: task, Access: access, Handoff: hv, Lifecycle: *lv, Results: rv}
			invoke := func() error {
				if err := verify(); err != nil {
					return err
				}
				callbackErr := visit(value, held)
				if err := verify(); err != nil {
					return err
				}
				return callbackErr
			}
			root := recovery.ComputerRoot{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID}
			if len(in.Mutations) == 0 {
				return computers.InspectClosedEmpty(ctx, root, func(empty recovery.ComputerEmptyInspection) error {
					value.EmptyMutations = &empty
					return invoke()
				})
			}
			return computers.InspectOwner(ctx, root, peer.ComputerSelection{OwnerID: in.OwnerID, ProfileID: in.Profile.ProfileID, ComputerID: in.ComputerID}, in.Mutations, func(retained recovery.ComputerOwnerInspection) error {
				value.Mutations = &retained
				return invoke()
			})
		})
	})
}
