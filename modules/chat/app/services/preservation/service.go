// Package preservation owns the sequences of the preserved-profile recovery
// commands: discovery and observation of a closed profile's original Chat
// under every held claim, and the trusted preparation that preserves that
// Chat, retires a fresh empty generation and acknowledges its handoff.
package preservation

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

// Dependencies are the Chat-owned ports of the preserved-profile recovery.
type Dependencies struct {
	Profiles   port.RecoveryProfiles
	Namespaces port.RecoveryNamespaces
	Journals   port.PreservedJournals
	Inventory  port.PreservedInventory
	Archive    port.PreservedArchive
	Stores     port.RecoveryStores
	Retirement port.RecoveryRetirement
	Handoffs   port.RecoveryHandoffs
	Empty      port.EmptyRecoveryPlanner
	Records    port.EmptyRecoveryRecordValidator
	// Computers reaches Computer only through its published closed inspections.
	Computers port.ComputerInspection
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

// InspectQuery selects one read-only inspection of the selected digests.
// Visit runs inside every held claim, between two complete rechecks.
type InspectQuery struct {
	Input port.PreservedRecoveryInput
	Visit func(port.PreservedRecoveryInspection) error
}

// InspectResult reports a completed inspection; the observation went to Visit.
type InspectResult struct{}

// Inspect observes the exact selected digests under every held claim. It has
// no command; it keeps the observation the native tests compare.
func (s *Service) Inspect(ctx context.Context, q InspectQuery) (*InspectResult, error) {
	if q.Visit == nil {
		return nil, archive.Refused
	}
	if err := s.retain(ctx, q.Input, false, func(v port.PreservedRecoveryInspection, _ *claims) error { return q.Visit(v) }); err != nil {
		return nil, err
	}
	return &InspectResult{}, nil
}

// ObserveQuery selects one observation of a known scope; its digests are zero
// and the observation supplies them.
type ObserveQuery struct {
	Input port.PreservedRecoveryInput
	Visit func(port.PreservedRecoveryInspection) error
}

// ObserveResult reports a completed observation; it went to Visit.
type ObserveResult struct{}

// Observe returns canonical metadata only. A later separately admitted
// preparation must select these exact bytes again; it cannot enable
// discovery. No native claim or mutable handle leaves this read-only visitor.
func (s *Service) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	if err := s.observe(ctx, q.Input, q.Visit); err != nil {
		return nil, err
	}
	return &ObserveResult{}, nil
}

func (s *Service) observe(ctx context.Context, in port.PreservedRecoveryInput, visit func(port.PreservedRecoveryInspection) error) error {
	if visit == nil || in.Selection.HandoffDigest != ([32]byte{}) || in.Selection.LifecycleDigest != ([32]byte{}) || in.Selection.ResultsDigest != ([32]byte{}) {
		return archive.Refused
	}
	return s.retain(ctx, in, true, func(v port.PreservedRecoveryInspection, _ *claims) error { return visit(v) })
}

// The handles never leave the service. Pure diagnostic visitors see only
// copied observations. The trusted preparation may record its fully verified
// physical archive after the exclusive rename; original path checks cannot be
// falsely claimed to pass after relocation.
type claims struct {
	h              port.PreservedHandoffClaim
	l              port.PreservedLifecycleClaim
	r              port.PreservedResultsClaim
	preserved      *port.RecoveryPreservation
	effectsStarted bool
	ctx            context.Context
	inventory      port.PreservedSnapshot
}

func (c *claims) verifyInventory(preserved *port.RecoveryPreservation) error {
	if c.inventory == nil {
		return handoff.Refused
	}
	return c.inventory.Verify(c.ctx, preserved)
}

func (c *claims) verifyOriginal() error {
	if c == nil || c.h == nil || c.l == nil || c.r == nil {
		return archive.Refused
	}
	return errors.Join(c.h.Verify(), c.l.Verify(), c.r.Verify(), c.verifyInventory(nil))
}

// Retain the complete task namespace and exact access -> handoff -> lifecycle
// -> results -> mutation lock order. All canonical scanners and original
// policies remain owned by their repositories. This observation supplies no
// maintenance or process authority; the initiating native host must own those
// separately.
func (s *Service) retain(ctx context.Context, in port.PreservedRecoveryInput, discover bool, visit func(port.PreservedRecoveryInspection, *claims) error) (resultErr error) {
	if ctx == nil || visit == nil {
		return archive.Refused
	}
	var err error
	ctx, err = Bind(ctx, s.deps.Now)
	if err != nil {
		return err
	}
	in.Mutations = append([]port.ComputerOwnerRecord(nil), in.Mutations...)
	if ctx.Err() != nil || !s.deps.Profiles.Valid(in.Profile) || !s.deps.ValidID(in.OwnerID) || !s.deps.ValidID(in.ComputerID) || in.Selection.BuildID != s.deps.BuildID || in.Selection.Current.Scope.ProfileID != in.Profile.ProfileID || !s.deps.ValidID(in.Selection.Current.Scope.BackendGeneration) || len(in.Mutations) > recovery.PreservedMutations {
		return archive.Refused
	}
	qualified, err := s.deps.Profiles.Qualify(in.Profile)
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, qualified.Close())
		if ctx.Err() != nil {
			resultErr = errors.Join(resultErr, archive.Refused)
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
	identity := port.JournalRoot{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	parent := port.JournalRoot{Device: in.Profile.Device, Inode: in.Profile.Inode, OwnerUID: chat.OwnerUID}
	if identity != in.Selection.Current.ChatRoot || parent != in.Selection.Current.ParentRoot {
		return archive.Refused
	}
	scope := in.Selection.Current.Scope
	computers := s.deps.Computers
	return s.deps.Namespaces.WithTask(ctx, task, func() error {
		return computers.InspectAccess(ctx, computer.Path, port.ComputerAccessBinding{ProfileID: in.Profile.ProfileID, OwnerID: in.OwnerID, ComputerID: in.ComputerID}, in.AccessDigest, func(access port.ComputerAccessInspection) (resultErr error) {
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
				return errors.Join(err, archive.Refused)
			}
			rv, err := r.Observation()
			if err != nil {
				return err
			}
			if hv.Scope != scope || lv.Scope != scope || rv.Scope != scope || lv.Root != identity {
				return archive.Refused
			}
			held.inventory, err = s.deps.Inventory.Capture(ctx, in.Profile, in.Selection.OperationID, chat)
			if err != nil {
				return err
			}
			steps := hv.Steps
			observation := port.PreservedRecoveryObservation{Scope: lv.Scope, ParentRoot: hv.ParentRoot, ChatRoot: hv.ChatRoot, ResultsRoot: rv.Root, ResultsStorageRoot: rv.StorageRoot, HandoffDigest: hv.HeadDigest, LifecycleDigest: lv.SnapshotDigest, ResultsDigest: rv.SnapshotDigest, HandoffSteps: steps, WriteCount: lv.WriteCount, TurnCount: lv.TurnCount, PlanCount: lv.PlanCount, ResultCount: rv.ResultCount, Incarnations: lv.Incarnations, RetirementPresent: lv.Retirement != nil, ResultsUnresolved: rv.Unresolved}
			if discover {
				in.Selection.HandoffDigest = hv.HeadDigest
				in.Selection.LifecycleDigest = lv.SnapshotDigest
				in.Selection.ResultsDigest = rv.SnapshotDigest
			}
			var retired *archive.RecordedEmptyRetirement
			if lv.Retirement != nil {
				retired = &archive.RecordedEmptyRetirement{PreviousRevision: lv.Retirement.PreviousRevision, Revision: lv.Retirement.Revision, TurnCount: lv.Retirement.TurnCount}
			}
			plan, err := Select(in.Selection, observation, hv.EmptyHead, retired, s.deps.Records, s.deps.Empty)
			if err != nil {
				return err
			}
			verify := func() error {
				if ctx.Err() != nil {
					return archive.Refused
				}
				if held.preserved != nil {
					err := errors.Join(s.deps.Archive.Verify(ctx, in.Profile, computer, task, held.preserved), held.verifyInventory(held.preserved))
					if err != nil || ctx.Err() != nil {
						return errors.Join(err, archive.Refused)
					}
					return nil
				}
				currentComputer, currentChat, err := qualified.Roots()
				currentTask, taskErr := qualified.TaskRoot()
				if err != nil || taskErr != nil || currentComputer != computer || currentChat != chat || currentTask != task {
					return archive.Refused
				}
				if err := held.verifyOriginal(); err != nil {
					return err
				}
				if err := s.deps.Inventory.Namespaces(ctx, computer, chat, task, steps); err != nil {
					return err
				}
				if ctx.Err() != nil {
					return archive.Refused
				}
				return nil
			}
			if err := verify(); err != nil {
				return err
			}
			value := port.PreservedRecoveryInspection{Plan: *plan, Computer: computer, Chat: chat, Task: task, Access: access, Handoff: hv, Lifecycle: *lv, Results: rv}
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
			root := port.ComputerRoot{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID}
			if len(in.Mutations) == 0 {
				return computers.InspectClosedEmpty(ctx, root, func(empty port.ComputerEmptyInspection) error {
					value.EmptyMutations = &empty
					return invoke()
				})
			}
			return computers.InspectOwner(ctx, root, port.ComputerSelection{OwnerID: in.OwnerID, ProfileID: in.Profile.ProfileID, ComputerID: in.ComputerID}, in.Mutations, func(retained port.ComputerOwnerInspection) error {
				value.Mutations = &retained
				return invoke()
			})
		})
	})
}
