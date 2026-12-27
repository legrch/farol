package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// Handoff reads the exact durable dispatch under the delivery claim. Observe
// supplies independently measured profile and helper liveness evidence.
type Handoff struct {
	Service          *Service
	Root, Slot, Home string
	Observe          func(context.Context, release.HelperSelfIdentity) (updaterdomain.Closure, error)
	finish           func(context.Context, updaterdomain.Closure) error
}

var _ capability.ClosedChecks = (*Handoff)(nil)

func (h *Handoff) command(op release.Operation, record string) UnprepareCommand {
	return UnprepareCommand{Root: h.Root, Slot: h.Slot, Version: op.Source.Version, BuildID: op.Source.BuildID, OperationID: op.ID, Record: record}
}

func (h *Handoff) Record(ctx context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (string, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if h == nil || h.Service == nil {
		return "", unknown
	}
	result, err := h.Service.recordSpawn(ctx, RecordSpawnCommand{UnprepareCommand: h.command(op, record), PID: child.PID, ProcessStart: child.ProcessStart}, &op)
	if err != nil {
		return "", err
	}
	return result.Record, nil
}

func (h *Handoff) Inspect(ctx context.Context, input release.HelperRequest, record string, child release.HelperSelfIdentity, acknowledged bool) (updaterdomain.Closure, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if h == nil || h.Service == nil || h.Observe == nil || input.Home != h.Home || h.Home == "" || input.InstallLocation == nil {
		return updaterdomain.Closure{}, unknown
	}
	switch *input.InstallLocation {
	case "shared":
		if h.Slot != sharedSlot {
			return updaterdomain.Closure{}, unknown
		}
	case "legacy":
		if h.Slot != h.Home+"/Applications/Farol.app" {
			return updaterdomain.Closure{}, unknown
		}
	default:
		return updaterdomain.Closure{}, unknown
	}
	op := release.Operation{ID: input.OperationID, Source: release.Build(input.Source), Target: release.Build(input.Target)}
	s := h.Service
	leave, err := s.enter(ctx, h.Root)
	if err != nil {
		return updaterdomain.Closure{}, err
	}
	defer leave()
	how := settled.BeforeDispatch
	if acknowledged {
		how = settled.AfterRefusal
	}
	check := func() bool {
		if ctx.Err() != nil || !s.owner.Current(s.priorRoot()) {
			return false
		}
		at, err := s.dispatched(h.command(op, record))
		if err != nil || *at.kept.Operation != op || at.kept.Staged == nil {
			return false
		}
		id := *at.kept.Staged
		if id.Device != input.StagedIdentity.Device || id.Inode != input.StagedIdentity.Inode || id.Birth != input.StagedBirth || id.Device == "" || id.Inode == "" || id.Birth == "" {
			return false
		}
		if child == (release.HelperSelfIdentity{}) {
			if acknowledged || at.kept.Named || at.kept.Helper != nil {
				return false
			}
		} else if child.PID <= 1 || child.ProcessStart == "" || !at.kept.Named || at.kept.Helper == nil || at.kept.Helper.PID != child.PID || at.kept.Helper.ProcessStart != child.ProcessStart {
			return false
		}
		pending, err := s.Updates.Restore(h.Root)
		if err != nil || pending != nil || s.journaled(h.Root, op) {
			return false
		}
		intent, _, err := s.Records.PendingRecord(h.Root)
		if err != nil || intent != nil || !s.Updates.Staged(h.Root, op, h.Slot == sharedSlot, id, how) {
			return false
		}
		return ctx.Err() == nil && s.owner.Current(s.priorRoot())
	}
	measure := func() bool {
		ok, err := s.Slot.Holds(ctx, h.Root+"/"+op.ID+"/"+settled.Copy, op.Target)
		if err != nil || !ok {
			return false
		}
		ok, err = s.Slot.Holds(ctx, h.Slot, op.Source)
		return err == nil && ok
	}
	return h.observeAround(ctx, child, check, measure)
}

// Installed corroborates a completed closed handoff against the durable dispatch,
// journal and installed slot. It does not settle or modify the operation.
func (h *Handoff) Installed(ctx context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (updaterdomain.Closure, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if h == nil || h.Service == nil || h.Observe == nil || child.PID <= 1 || child.ProcessStart == "" {
		return updaterdomain.Closure{}, unknown
	}
	s := h.Service
	leave, err := s.enter(ctx, h.Root)
	if err != nil {
		return updaterdomain.Closure{}, err
	}
	defer leave()
	check := func() bool {
		if ctx.Err() != nil || !s.owner.Current(s.priorRoot()) {
			return false
		}
		at, err := s.dispatched(h.command(op, record))
		if err != nil || *at.kept.Operation != op || !at.kept.Named || at.kept.Helper == nil || at.kept.Helper.PID != child.PID || at.kept.Helper.ProcessStart != child.ProcessStart {
			return false
		}
		pending, err := s.Updates.Restore(h.Root)
		if err != nil || pending != nil {
			return false
		}
		intent, _, err := s.Records.PendingRecord(h.Root)
		if err != nil || intent != nil {
			return false
		}
		journal, err := s.Updates.Journal(h.Root, op)
		return err == nil && journal != nil && journal.Operation == op && journal.Phase == "verified" &&
			s.Processes.Gone(ctx, child.PID) && ctx.Err() == nil && s.owner.Current(s.priorRoot())
	}
	installed := func() bool {
		ok, err := s.Slot.Holds(ctx, h.Slot, op.Target)
		return err == nil && ok
	}
	return h.observeAround(ctx, child, check, installed)
}

// A tree measurement can outlive the closed desktop generation. Corroborate
// the same closure on both sides of the final measurement, then recheck the
// record and owner under the original delivery claim.
func (h *Handoff) observeAround(ctx context.Context, child release.HelperSelfIdentity, check, measure func() bool) (updaterdomain.Closure, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if !check() || !measure() || !check() {
		return updaterdomain.Closure{}, unknown
	}
	first, err := h.Observe(ctx, child)
	if err != nil || !check() || !measure() || !check() {
		return updaterdomain.Closure{}, unknown
	}
	last, err := h.Observe(ctx, child)
	if err != nil || first != last || !check() {
		return updaterdomain.Closure{}, unknown
	}
	// The saved pair is inspected after the last observation. Do not let
	// that read outlive the dispatch claim or mask a changed record.
	if h.finish != nil {
		if err := h.finish(ctx, last); err != nil {
			return updaterdomain.Closure{}, err
		}
		if !check() {
			return updaterdomain.Closure{}, unknown
		}
	}
	return last, nil
}
