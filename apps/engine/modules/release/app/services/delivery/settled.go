package delivery

import (
	"bytes"
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/check"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
)

// sharedSlot is the one place where more than one user's Farol may be installed.
// A binding says whether its operation is for it.
const sharedSlot = "/Applications/Farol.app"

// SettleCommand is what only the desktop knows of a start: which build runs and
// where it is installed. Source is nil until Settle asked for it.
type SettleCommand struct {
	Root, Slot string
	Running    selection.Running
	Source     *Source
}

// Source is the running build as its accepted source, which the desktop reads from
// how it was installed. Digest is empty if nothing confirms it.
type Source struct {
	Digest string
	Image  delivery.Image
}

// Outcome is how a start found the last update.
type Outcome string

// The outcomes. Asked is not one yet: Settle needs the source and is asked again.
const (
	Idle        Outcome = "idle"
	Offered     Outcome = "ready"
	Ended       Outcome = "settled"
	Interrupted Outcome = "interrupted"
	Asked       Outcome = "source"
)

// SettleResult is what a start found. Phase is that of a restart that ended just
// now, Declined the build a restart did not leave installed. The rest is of a ready
// update: Record is the digest of the record that was admitted, and BlockedBy why the
// update is still here though a restart was asked for.
type SettleResult struct {
	Outcome         Outcome
	Phase, Declined string
	Handle, Notes   string
	ID, Record      string
	Manifest        []byte
	BlockedBy       delivery.Code
}

// start is one reading of the records.
type start struct {
	SettleCommand
	pending      *settled.Restore
	intent       *delivery.Intent
	intentDigest string
	receipt      *settled.Receipt
	raw          []byte
	// ready is whether kept is offered, and not what a receipt remembers.
	ready    bool
	record   settled.Record
	kept     settled.Kept
	manifest selection.Manifest
}

// target is the build of the update.
func (at *start) target() release.Build {
	return release.Build{Digest: at.manifest.ArtifactSha256, Version: at.manifest.Version, BuildID: at.manifest.BuildID}
}

// enter runs inside the worker. Shutdown can stop waiting and transfer the
// profile while this worker still holds the update folders. Cancellation after
// acquiring the claim also catches a worker scheduled only after that transfer.
func (s *Service) enter(ctx context.Context, root string) (func(), error) {
	if s.spanned != "" {
		// A step under the claim of its whole command is admitted as under a
		// claim of its own, and leaves that one in place.
		if root != s.spanned || ctx.Err() != nil || s.owner == nil || !s.owner.Current(s.priorRoot()) || !s.owner.Whole() {
			return nil, delivery.Uncertain(settled.Unavailable)
		}
		return func() {}, nil
	}
	owner, err := s.Folders.Claim(root)
	return s.own(ctx, owner, err)
}

// span claims the root for all the steps of one command. Between them nobody
// else may bring anything in, and nor may anybody while a helper works on them.
func (s *Service) span(ctx context.Context, root string) (func(), error) {
	if root == "" || s.owner != nil || s.spanned != "" {
		return nil, delivery.Uncertain(settled.Unavailable)
	}
	leave, err := s.enter(ctx, root)
	if err != nil {
		return nil, err
	}
	s.spanned = root
	return func() {
		s.spanned = ""
		leave()
	}, nil
}

// own keeps a claim for the command that made it.
func (s *Service) own(ctx context.Context, owner repo.DeliveryOwner, err error) (func(), error) {
	if err != nil {
		return nil, delivery.Uncertain(settled.Unavailable)
	}
	if ctx.Err() != nil || !owner.Current(s.priorRoot()) {
		owner.Release()
		return nil, delivery.Uncertain(settled.Unavailable)
	}
	s.owner = owner
	return func() {
		s.owner = nil
		owner.Release()
	}, nil
}

func (s *Service) priorRoot() *lease.Place {
	if s.cleanup != nil {
		return s.cleanup.Root
	}
	return nil
}

// Settle ends what an earlier process of Farol left of an update, first of all
// after a start, and says what is there now. Every step may be repeated: until the
// last one the record that a restart began with stays, and the next start decides
// the same again. What cannot be proven stays as it is, and nothing is tried anew.
func (s *Service) Settle(ctx context.Context, command SettleCommand) (*SettleResult, error) {
	// Only a start puts back what an ended process was retiring.
	owner, err := s.Folders.Recover(ctx, command.Root, s.priorRoot())
	leave, err := s.own(ctx, owner, err)
	if err != nil {
		return nil, err
	}
	defer leave()
	return s.settleOwned(ctx, command, nil, nil)
}

// Both startup and an explicit offline command enter once, retaining the
// same delivery claim from their first observation through recovery.
func (s *Service) settleOwned(ctx context.Context, command SettleCommand, prior *previous, vacant func() bool) (*SettleResult, error) {
	marker, damaged := s.Updates.Marker(command.Root)
	if prior != nil {
		if damaged != nil {
			return nil, unread(damaged)
		}
		// Reading the marker can block. Confirm the original processes still
		// describe these records immediately before we touch any extractions.
		if err := s.confirmPrevious(ctx, &start{SettleCommand: command}, *prior); err != nil {
			return nil, err
		}
	}
	// The explicit first import must still be vacant after the blocking
	// observations above. Startup recovery keeps its existing authority.
	if vacant != nil && (marker != nil || !vacant() || ctx.Err() != nil || !s.owner.Current(s.priorRoot())) {
		return nil, delivery.Uncertain(settled.Unavailable)
	}
	// Once: what this start could not remove stays an objection to the end of it.
	if s.cleanup == nil {
		if _, err := s.Cleanup(ctx, CleanupCommand{Root: command.Root}); err != nil {
			return nil, err
		}
	}
	if prior != nil && (s.cleanup == nil || s.cleanup.Root == nil || !s.cleanup.Complete() || ctx.Err() != nil || !s.owner.Current(s.cleanup.Root)) {
		return nil, delivery.Uncertain(delivery.ExtractionUnconfirmed)
	}
	if marker != nil || damaged != nil {
		// The marker may name a copy that a record is about to give up.
		if _, err := s.settle(ctx, command, true, prior); err != nil && prior != nil {
			return nil, err
		}
	}
	if damaged != nil {
		return nil, unread(damaged)
	}
	if marker != nil {
		if err := s.unfence(command.Root, *marker); err != nil {
			return nil, err
		}
	}
	return s.settle(ctx, command, false, prior)
}

// unread is a record that could not be read: damaged, or for an unknown reason.
func unread(err error) error {
	var failure *delivery.Failure
	if errors.As(err, &failure) {
		return failure
	}
	return delivery.Uncertain(settled.Unavailable)
}

// unfence removes the marker once nothing is unpacked any more.
func (s *Service) unfence(root string, marker settled.Marker) error {
	unknown := delivery.Uncertain(delivery.StagingUnknown)
	id, ours := marker.Copy(root)
	if !ours || !s.cleanup.Complete() || s.cleanup.Root == nil {
		return unknown
	}
	if id != "" {
		// The folder of an operation that is gone holds no copy.
		if folder, err := s.Folders.Look(root, id); err != nil {
			return unknown
		} else if folder != nil {
			if left, err := s.Folders.Look(root+"/"+id, settled.Copy); err != nil || left != nil {
				return unknown
			}
		}
	}
	if err := s.Updates.DropMarker(root, marker, *s.cleanup.Root); err != nil {
		var failure *delivery.Failure
		if errors.As(err, &failure) {
			return failure
		}
		return unknown
	}
	return nil
}

// settle does it. copies ends it behind the copy of a restart that did not begin.
func (s *Service) settle(ctx context.Context, command SettleCommand, copies bool, prior *previous) (*SettleResult, error) {
	at := &start{SettleCommand: command}
	interrupted, err := s.read(ctx, at, prior)
	if err != nil {
		return nil, err
	}
	if !at.ready && at.receipt != nil && at.pending == nil && command.Slot == sharedSlot && at.receipt.Superseded(command.Running) {
		switch {
		case command.Source == nil:
			return &SettleResult{Outcome: Asked}, nil
		case command.Source.Digest == "":
			return nil, delivery.Uncertain(settled.AcceptedUnconfirmed)
		}
		return &SettleResult{Outcome: Idle}, nil
	}
	if !at.ready && at.receipt == nil {
		switch {
		case at.pending != nil:
			return nil, delivery.Uncertain(settled.RestoreUnknown)
		case interrupted:
			return &SettleResult{Outcome: Interrupted}, nil
		}
		return &SettleResult{Outcome: Idle}, nil
	}
	if err := s.admit(at); err != nil {
		return nil, err
	}
	if at.intent != nil && settled.Conflicts(*at.intent, at.kept, at.manifest) {
		if at.pending != nil || !settled.Replaces(*at.intent, at.kept, at.Root) {
			return nil, delivery.Uncertain(delivery.StagingUnknown)
		}
		if err := s.interrupted(ctx, at); err != nil {
			return nil, err
		}
	}
	if at.pending != nil && at.pending.NotStartedAt != nil {
		if err := s.unbegun(ctx, at); err != nil {
			return nil, err
		}
	}
	if at.kept.Preparation != nil {
		if err := s.unprepare(ctx, at, settled.AtStartup); err != nil {
			return nil, err
		}
	}
	if copies {
		if prior != nil {
			prior.advance(at)
		}
		return &SettleResult{Outcome: Idle}, nil
	}
	if at.kept.Operation != nil {
		if ended, err := s.end(ctx, at); err != nil || ended != nil {
			return ended, err
		}
	}
	if at.pending != nil {
		return nil, delivery.Uncertain(settled.RestoreUnknown)
	}
	return s.offer(ctx, at)
}

// readStart only observes records. Nothing is reconciled before they are admitted.
func (s *Service) readStart(at *start) (err error) {
	if at.intent, at.intentDigest, err = s.Records.PendingRecord(at.Root); err != nil {
		return unread(err)
	}
	if at.pending, err = s.Updates.Restore(at.Root); err != nil {
		return unread(err)
	}
	kept, record, err := s.Updates.Ready(at.Root)
	if err != nil {
		return unread(err)
	}
	if kept != nil {
		at.ready, at.record, at.kept = true, record, *kept
	}
	return nil
}

// read checks the exact records it will use, before even reconciling a
// download. An offline reader already saw the receipt behind any offer.
func (s *Service) read(ctx context.Context, at *start, prior *previous) (interrupted bool, err error) {
	if prior != nil {
		if err := s.confirmPrevious(ctx, at, *prior); err != nil {
			return false, err
		}
	} else if err := s.readStart(at); err != nil {
		return false, err
	}
	if at.ready {
		return false, nil
	}
	if at.intent != nil {
		if at.pending != nil {
			return false, delivery.Uncertain(settled.RestoreUnknown)
		}
		if err := s.interrupted(ctx, at); err != nil {
			return false, err
		}
		interrupted = true
		if prior != nil {
			prior.pending, prior.written = "", 0
		}
	}
	if prior == nil {
		if at.receipt, at.raw, err = s.Updates.Receipt(at.Root); err != nil {
			return false, unread(err)
		}
	}
	if at.receipt != nil {
		at.kept = at.receipt.Kept
	}
	return interrupted, nil
}

// interrupted ends the download that an ended process left, and keeps the offer
// beside it, if there is one, as it is.
func (s *Service) interrupted(ctx context.Context, at *start) error {
	if _, err := s.reconcile(ctx, ReconcileCommand{Root: at.Root}, at.intent, at.intentDigest, at.record.Digest); err != nil {
		// These three say why the folder was kept.
		var failure *delivery.Failure
		if errors.As(err, &failure) {
			switch failure.Code {
			case delivery.ExtractionUnconfirmed, delivery.FolderChanged, delivery.FolderDisplaced:
				return failure
			}
		}
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	at.intent = nil
	return nil
}

// admit checks what the records name against each other, before any of it counts.
func (s *Service) admit(at *start) error {
	named := []*release.Operation{at.kept.Operation, at.kept.Preparation}
	if at.pending != nil {
		named = append(named, &at.pending.Operation)
	}
	var first *release.Operation
	for _, op := range named {
		if op == nil {
			continue
		}
		if !s.Updates.Bound(at.Root, *op, at.Slot == sharedSlot) {
			return delivery.Uncertain(settled.BindingUnconfirmed)
		}
		if first == nil {
			first = op
		}
	}
	if at.kept.ID != "" {
		if found, err := s.Folders.Look(at.Root, delivery.FolderPrefix+at.kept.ID); err != nil || found == nil || !found.Private {
			return delivery.Uncertain(settled.Unavailable)
		}
	}
	read, refusal := selection.Readmit(at.kept.Saved(), s.Pin)
	if refusal != "" {
		return delivery.Uncertain(delivery.Code(refusal))
	}
	at.manifest = read.Manifest
	if first != nil && (first.Target != at.target() || !settled.Runs(at.Running, first.Source) && !settled.Runs(at.Running, first.Target)) {
		return delivery.Uncertain(settled.IdentityMismatch)
	}
	return nil
}

// installed is the side of the operation that is installed, nil for neither.
func (s *Service) installed(ctx context.Context, at *start, op release.Operation) (*release.Build, error) {
	sides := []release.Build{op.Target, op.Source}
	if settled.Runs(at.Running, op.Source) {
		sides = []release.Build{op.Source, op.Target}
	}
	for _, side := range sides {
		if held, err := s.Slot.Holds(ctx, at.Slot, side); err != nil {
			return nil, delivery.Uncertain(settled.Unavailable)
		} else if held {
			return &side, nil
		}
	}
	return nil, nil
}

// A slow measurement, journal check or archive retirement can outlive
// the record we admitted. Recheck before asking the repository to retire
// only the same bytes under the original claim.
func (s *Service) dropRestore(ctx context.Context, at *start) error {
	current, err := s.Updates.Restore(at.Root)
	if err != nil || current == nil || at.pending == nil || current.Digest == "" || current.Digest != at.pending.Digest || ctx.Err() != nil || !s.owner.Current(s.priorRoot()) {
		return delivery.Uncertain(settled.RestoreUnknown)
	}
	return s.Updates.DropRestore(at.Root, at.pending.Digest, s.owner)
}

func (s *Service) dropReady(ctx context.Context, at *start) error {
	kept, record, err := s.Updates.Ready(at.Root)
	if err != nil || kept == nil || record.Digest == "" || record.Digest != at.record.Digest || ctx.Err() != nil || !s.owner.Current(s.priorRoot()) {
		return delivery.Uncertain(settled.Unavailable)
	}
	return s.Updates.DropReady(at.Root, at.record.Digest, s.owner)
}

// unbegun gives up the record of a way back whose helper never started.
func (s *Service) unbegun(ctx context.Context, at *start) error {
	op := at.pending.Operation
	installed, err := s.installed(ctx, at, op)
	if err != nil {
		return err
	}
	mismatch := delivery.Uncertain(settled.IdentityMismatch)
	if at.kept.Operation == nil || *at.kept.Operation != op || installed == nil || *installed != *at.pending.NotStartedAt ||
		!settled.Runs(at.Running, *installed) {
		return mismatch
	}
	if journal, err := s.Updates.Journal(at.Root, op); err != nil || journal == nil {
		return unread(err)
	} else if journal.Phase != at.pending.Prior {
		return mismatch
	}
	if s.dropRestore(ctx, at) != nil {
		return delivery.Uncertain(settled.Unavailable)
	}
	at.pending = nil
	return nil
}

// verifiedCopy belongs to the archive extraction, not to the path in a request.
type verifiedCopy struct{ slot, app string }

// PrepareCommand names the installed side and the record the owner admitted.
// The target comes from the manifest of the extraction this service holds.
type PrepareCommand struct {
	Root, Slot, Version, BuildVersion, BuildID, Digest, OperationID, Record string
}

// PrepareResult is the digest of the preparation. It fences any later undo.
type PrepareResult struct {
	Record    string
	operation release.Operation
	staged    delivery.Identity
}

// Prepare records ownership before moving the verified application. A lost answer leaves
// recovery to startup, even if the caller still has the original ready record.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	leave, err := s.enter(ctx, cmd.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	held := s.opened
	if held == nil || held.checked == nil || held.checked.app == "" || held.checked.slot != cmd.Slot || held.root != cmd.Root ||
		cmd.Record == "" || cmd.Digest == "" || cmd.OperationID == "" {
		return nil, unknown
	}
	kept, record, err := s.Updates.Ready(cmd.Root)
	if err != nil || kept == nil || record.Digest != cmd.Record || kept.Handle != held.handle || kept.ID != held.id ||
		kept.Operation != nil || kept.Preparation != nil || kept.Helper != nil || kept.ArchiveGone() {
		return nil, unknown
	}
	if pending, err := s.Updates.Restore(cmd.Root); err != nil || pending != nil {
		return nil, unknown
	}
	at := &start{ready: true, kept: *kept, record: record}
	at.Root, at.Slot = cmd.Root, cmd.Slot
	at.Running.Version, at.Running.BuildID, at.Running.BuildVersion = cmd.Version, cmd.BuildID, cmd.BuildVersion
	op := release.Operation{
		ID:     cmd.OperationID,
		Source: release.Build{Version: cmd.Version, BuildID: cmd.BuildID, Digest: cmd.Digest},
		Target: release.Build{Version: held.release.Version, BuildID: held.release.BuildID, Digest: held.release.ArtifactSha256},
	}
	// Startup can return the offer with an explicit null after proving
	// that an older helper never started. It names no helper of this attempt.
	at.kept.Named = false
	if err := s.admit(at); err != nil {
		return nil, err
	}
	if at.manifest != held.release || op.Target != at.target() || !settled.Runs(at.Running, op.Source) || !at.Running.Installed.Precedes(at.manifest) {
		return nil, unknown
	}
	same, err := s.Slot.Holds(ctx, at.Slot, op.Source)
	if err != nil || !same || ctx.Err() != nil {
		return nil, unknown
	}
	if !held.extraction.SameBundle() {
		return nil, unknown
	}
	held.checked = nil
	held.preparing = true
	current := func() bool { return s.owner.Current(s.priorRoot()) }
	created, err := s.Updates.Allocate(ctx, at.Root, op, at.Slot == sharedSlot, current)
	if err != nil || created == nil || s.journaled(at.Root, op) {
		return nil, unknown
	}
	ownsDirectory := func() bool {
		now, err := s.Folders.Look(at.Root, op.ID)
		return err == nil && now != nil && now.Private && now.Identity == *created && current()
	}
	at.kept.Preparation = &op
	names, err := s.Updates.Entries(at.Root, op)
	if err != nil || len(names) != 1 || names[0] != settled.Binding ||
		!s.Updates.Bound(at.Root, op, at.Slot == sharedSlot) || ctx.Err() != nil || !ownsDirectory() || !held.extraction.SameBundle() {
		return nil, unknown
	}
	// Record the identity before the move, including for a crash during sync.
	x := held.extraction
	source, err := s.Folders.Look(x.Root(), verification.App)
	if err != nil || source == nil || !x.MatchesBundle(source.Identity) {
		return nil, unknown
	}
	at.kept.Staged = &source.Identity
	if !ownsDirectory() || s.keep(at) != nil {
		return nil, unknown
	}
	fence := func(ctx context.Context) error {
		same, err := s.Slot.Holds(ctx, at.Slot, op.Source)
		if err != nil || !same || s.journaled(at.Root, op) || !s.Updates.Bound(at.Root, op, at.Slot == sharedSlot) {
			return unknown
		}
		if pending, err := s.Updates.Restore(at.Root); err != nil || pending != nil {
			return unknown
		}
		again, record, err := s.Updates.Ready(at.Root)
		if err != nil || again == nil || record.Digest != at.record.Digest || !ownsDirectory() || ctx.Err() != nil {
			return unknown
		}
		return nil
	}
	if x.Place(ctx, at.Root, op.ID, op.Target.Digest, func(ctx context.Context) error {
		if err := fence(ctx); err != nil {
			return err
		}
		entries, err := s.Updates.Entries(at.Root, op)
		if err != nil || len(entries) != 1 || entries[0] != settled.Binding || !x.MatchesBundle(source.Identity) {
			return unknown
		}
		return nil
	}) != nil {
		return nil, unknown
	}
	if ctx.Err() != nil || !s.owner.Current(s.priorRoot()) || s.discard() != nil || fence(ctx) != nil {
		return nil, unknown
	}
	staged, err := s.Folders.Look(at.Root+"/"+op.ID, settled.Copy)
	if err != nil || staged == nil || staged.Identity != source.Identity || !ownsDirectory() || ctx.Err() != nil {
		return nil, unknown
	}
	return &PrepareResult{Record: at.record.Digest, operation: op, staged: staged.Identity}, nil
}

// UnprepareCommand identifies the preparation published before the copy.
// Record is the digest of that write, never one read after admission was lost.
type UnprepareCommand struct {
	Root, Slot, Version, BuildID, OperationID, Record string
}

// UnprepareResult names the record that once again offers the archive.
type UnprepareResult struct{ Record string }

// Unprepare ends a copy before dispatch while the desktop still holds admission.
// Unlike startup this must never settle another operation or reconcile a download.
func (s *Service) Unprepare(ctx context.Context, command UnprepareCommand) (*UnprepareResult, error) {
	leave, err := s.enter(ctx, command.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	at, err := s.preparation(command)
	if err != nil {
		return nil, err
	}
	if err := s.unprepare(ctx, at, settled.BeforeDispatch); err != nil {
		return nil, err
	}
	return &UnprepareResult{Record: at.record.Digest}, nil
}

func (s *Service) preparation(command UnprepareCommand) (*start, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	kept, record, err := s.Updates.Ready(command.Root)
	if err != nil || kept == nil || command.Record == "" || record.Digest != command.Record ||
		kept.Preparation == nil || kept.Preparation.ID != command.OperationID || kept.Operation != nil ||
		kept.Staged == nil || kept.Named || kept.ArchiveGone() {
		return nil, unknown
	}
	if pending, err := s.Updates.Restore(command.Root); err != nil || pending != nil {
		return nil, unknown
	}
	at := &start{ready: true, kept: *kept, record: record}
	at.Root, at.Slot = command.Root, command.Slot
	at.Running.Version, at.Running.BuildID = command.Version, command.BuildID
	if err := s.admit(at); err != nil {
		return nil, err
	}
	return at, nil
}

// DispatchIntentCommand identifies the exact preparation admitted after the browser recheck.
type DispatchIntentCommand UnprepareCommand

// DispatchIntentResult identifies the durable intent before any process is launched.
type DispatchIntentResult struct {
	Record    string
	operation release.Operation
	staged    delivery.Identity
}

// DispatchIntent consumes the preparation once. A lost result leaves settlement
// to the next owner, never permission to start a helper or to try again.
func (s *Service) DispatchIntent(ctx context.Context, cmd DispatchIntentCommand) (*DispatchIntentResult, error) {
	leave, err := s.enter(ctx, cmd.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	return s.dispatchOwned(ctx, cmd)
}

// dispatchOwned is DispatchIntent under a claim that the caller keeps.
func (s *Service) dispatchOwned(ctx context.Context, cmd DispatchIntentCommand) (*DispatchIntentResult, error) {
	at, err := s.preparation(UnprepareCommand(cmd))
	if err != nil {
		return nil, err
	}
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	op := *at.kept.Preparation
	directory := at.Root + "/" + op.ID
	same := func() bool {
		if ctx.Err() != nil || !s.owner.Current(s.priorRoot()) || at.kept.Staged == nil {
			return false
		}
		return s.Updates.Staged(at.Root, op, at.Slot == sharedSlot, *at.kept.Staged, settled.BeforeDispatch)
	}
	if !same() || !settled.Runs(at.Running, op.Source) {
		return nil, unknown
	}
	matches, err := s.Slot.Holds(ctx, directory+"/"+settled.Copy, op.Target)
	if err != nil || !matches {
		return nil, unknown
	}
	matches, err = s.Slot.Holds(ctx, at.Slot, op.Source)
	if err != nil || !matches || !same() || s.journaled(at.Root, op) {
		return nil, unknown
	}
	if pending, err := s.Updates.Restore(cmd.Root); err != nil || pending != nil || ctx.Err() != nil {
		return nil, unknown
	}
	at.kept.Operation, at.kept.Preparation = &op, nil
	if s.keep(at) != nil || ctx.Err() != nil || !same() {
		return nil, unknown
	}
	return &DispatchIntentResult{Record: at.record.Digest, operation: *at.kept.Operation, staged: *at.kept.Staged}, nil
}

// dispatched reads the last acknowledged launch record under the caller's claim.
func (s *Service) dispatched(cmd UnprepareCommand) (*start, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	kept, record, err := s.Updates.Ready(cmd.Root)
	if err != nil || kept == nil || cmd.Record == "" || record.Digest != cmd.Record || kept.Operation == nil ||
		kept.Operation.ID != cmd.OperationID || kept.Preparation != nil || kept.Staged == nil || kept.ArchiveGone() {
		return nil, unknown
	}
	op := *kept.Operation
	at := &start{ready: true, kept: *kept, record: record}
	at.Root, at.Slot = cmd.Root, cmd.Slot
	at.Running.Version, at.Running.BuildID = cmd.Version, cmd.BuildID
	if !settled.Runs(at.Running, op.Source) || s.admit(at) != nil {
		return nil, unknown
	}
	return at, nil
}

// RecordSpawnCommand names one transition of the original child. The first
// records its PID. Only the next one may add its observed process start.
type RecordSpawnCommand struct {
	UnprepareCommand
	PID          int64
	ProcessStart string
}

// RecordSpawnResult identifies the record required for the next transition.
type RecordSpawnResult struct{ Record string }

// RecordSpawn holds the profile until publication finishes, even if the caller
// leaves. An unanswered write can never be used to authorize the request.
func (s *Service) RecordSpawn(ctx context.Context, cmd RecordSpawnCommand) (*RecordSpawnResult, error) {
	return s.recordSpawn(ctx, cmd, nil)
}

// The closed parent binds both writes to the original operation and also
// excludes a newly observed import, under this same delivery claim.
func (s *Service) recordSpawn(ctx context.Context, cmd RecordSpawnCommand, expected *release.Operation) (*RecordSpawnResult, error) {
	leave, err := s.enter(ctx, cmd.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	return s.recordOwned(ctx, cmd, expected)
}

// recordOwned is one RecordSpawn transition under a claim that the caller keeps.
func (s *Service) recordOwned(ctx context.Context, cmd RecordSpawnCommand, expected *release.Operation) (*RecordSpawnResult, error) {
	at, err := s.dispatched(cmd.UnprepareCommand)
	if err != nil {
		return nil, err
	}
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if cmd.PID < 2 || cmd.PID > 9007199254740991 {
		return nil, unknown
	}
	h := at.kept.Helper
	if cmd.ProcessStart == "" {
		if at.kept.Named || h != nil {
			return nil, unknown
		}
	} else if !check.Fits(cmd.ProcessStart, 1, 128) || !at.kept.Named || h == nil || h.PID != cmd.PID || h.ProcessStart != "" {
		return nil, unknown
	}
	op := *at.kept.Operation
	if expected != nil && *expected != op {
		return nil, unknown
	}
	current := func() bool {
		if ctx.Err() != nil || !s.owner.Current(s.priorRoot()) || s.journaled(at.Root, op) {
			return false
		}
		if expected != nil {
			intent, _, err := s.Records.PendingRecord(cmd.Root)
			if err != nil || intent != nil {
				return false
			}
		}
		pending, err := s.Updates.Restore(cmd.Root)
		return err == nil && pending == nil && s.Updates.Staged(at.Root, op, at.Slot == sharedSlot, *at.kept.Staged, settled.BeforeDispatch) && ctx.Err() == nil
	}
	if !current() {
		return nil, unknown
	}
	at.kept.Named = true
	at.kept.Helper = &release.Helper{PID: cmd.PID, ProcessStart: cmd.ProcessStart}
	if s.keep(at) != nil || !current() {
		return nil, unknown
	}
	return &RecordSpawnResult{Record: at.record.Digest}, nil
}

// WithdrawRefusalCommand carries the launcher's confirmed no-effect result.
type WithdrawRefusalCommand struct {
	UnprepareCommand
	Status, Reason string
}

// WithdrawRefusalResult identifies the offer after reclaiming its staged bundle.
type WithdrawRefusalResult struct{ Record string }

// WithdrawRefusal converts the exact dispatch into a recoverable preparation
// before clearing any bytes. A lost response never authorizes another launch.
func (s *Service) WithdrawRefusal(ctx context.Context, cmd WithdrawRefusalCommand) (*WithdrawRefusalResult, error) {
	leave, err := s.enter(ctx, cmd.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	return s.withdrawOwned(ctx, cmd, false)
}

// withdrawOwned is WithdrawRefusal under a claim that the caller keeps. With
// publish it also writes the refusal, once the record, the slot and the absent
// journal have confirmed it. Otherwise the caller has written it before.
func (s *Service) withdrawOwned(ctx context.Context, cmd WithdrawRefusalCommand, publish bool) (*WithdrawRefusalResult, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	at, err := s.dispatched(cmd.UnprepareCommand)
	if err != nil {
		return nil, err
	}
	kept := &at.kept
	op := *kept.Operation
	how := settled.BeforeDispatch
	switch cmd.Status {
	case "not_started":
		if kept.Named || kept.Helper != nil || !updater.NoProcessReason(cmd.Reason) {
			return nil, unknown
		}
	case "refused":
		h := kept.Helper
		if !kept.Named || h == nil || h.PID <= 1 || h.ProcessStart == "" || !updater.Code(cmd.Reason) || updater.NoProcessReason(cmd.Reason) || cmd.Reason == settled.NotStarted || !s.Processes.Gone(ctx, h.PID) {
			return nil, unknown
		}
		how = settled.AfterRefusal
	default:
		return nil, unknown
	}
	same, err := s.Slot.Holds(ctx, at.Slot, op.Source)
	if err != nil || !same || s.journaled(at.Root, op) {
		return nil, unknown
	}
	if publish && (ctx.Err() != nil || !s.owner.Current(s.priorRoot()) || s.Updates.KeepRefusal(at.Root, op, cmd.Reason) != nil) {
		return nil, unknown
	}
	if !s.Updates.MatchingRefusal(at.Root, op, cmd.Reason) ||
		!s.Updates.Staged(at.Root, op, at.Slot == sharedSlot, *kept.Staged, how) {
		return nil, unknown
	}
	if pending, err := s.Updates.Restore(cmd.Root); err != nil || pending != nil || ctx.Err() != nil {
		return nil, unknown
	}
	at.kept.Operation, at.kept.Named, at.kept.Helper, at.kept.Preparation = nil, true, nil, &op
	if s.keep(at) != nil || s.unprepare(ctx, at, how) != nil {
		return nil, unknown
	}
	return &WithdrawRefusalResult{Record: at.record.Digest}, nil
}

// unprepare gives up the copy of a restart that did not begin. The binding stays,
// for a start behind a lost last write to check this very slot again.
func (s *Service) unprepare(ctx context.Context, at *start, how settled.Removal) error {
	op := *at.kept.Preparation
	installed, err := s.installed(ctx, at, op)
	if err != nil {
		return err
	}
	if !at.ready || at.pending != nil || at.kept.Operation != nil || at.kept.Helper != nil ||
		settled.Settled(op, installed, at.Running) != settled.RolledBack || s.journaled(at.Root, op) {
		return delivery.Uncertain(settled.PreparationUnknown)
	}
	// Measuring the installation can take time. A live cancellation is
	// allowed to see a helper log only after a confirmed process exit.
	if how != settled.AtStartup {
		entries, err := s.Updates.Entries(at.Root, op)
		if err != nil || !how.Allows(entries) || ctx.Err() != nil {
			return delivery.Uncertain(settled.PreparationUnknown)
		}
	}
	still, current, err := s.Updates.Ready(at.Root)
	if err != nil || still == nil || current.Digest != at.record.Digest || ctx.Err() != nil {
		return delivery.Uncertain(settled.PreparationUnknown)
	}
	return s.withdraw(at, op, how)
}

// journaled is whether there may be a journal of the operation, in any state.
func (s *Service) journaled(root string, op release.Operation) bool {
	journal, err := s.Updates.Journal(root, op)
	return journal != nil || err != nil
}

// withdraw removes the copy, and then the word that one was being made.
func (s *Service) withdraw(at *start, op release.Operation, how settled.Removal) error {
	unknown := delivery.Uncertain(settled.Unavailable)
	if !s.owner.Current(s.priorRoot()) || s.Updates.DropCopy(at.Root, op, at.Slot == sharedSlot, how, at.kept.Staged) != nil {
		return unknown
	}
	at.kept.Preparation = nil
	at.kept.Staged = nil
	if s.keep(at) != nil {
		return unknown
	}
	return nil
}

// keep writes the record of the ready update, which is then the one that counts.
func (s *Service) keep(at *start) (err error) {
	if !s.owner.Current(s.priorRoot()) {
		return delivery.Uncertain(settled.Unavailable)
	}
	at.record.Digest, err = s.Updates.Keep(at.Root, at.kept, at.record.Digest)
	return err
}

// end settles a restart whose helper may have done anything between nothing and
// all of it. It is nil without an error when nothing began: the update is then
// ready as before.
func (s *Service) end(ctx context.Context, at *start) (*SettleResult, error) {
	op, unknown := *at.kept.Operation, delivery.Uncertain(settled.Unavailable)
	if at.pending != nil && at.pending.Operation != op {
		return nil, delivery.Uncertain(settled.OperationMismatch)
	}
	journal, err := s.Updates.Journal(at.Root, op)
	if err != nil {
		return nil, unread(err)
	}
	// A way back has a helper of its own, whatever became of the first one.
	helper := at.kept.Helper
	if at.pending != nil {
		helper = at.pending.Helper
	}
	gone := func() bool { return helper != nil && s.Processes.Gone(ctx, helper.PID) }
	ended := gone()
	installed, err := s.installed(ctx, at, op)
	if err != nil {
		return nil, err
	}
	phase := settled.Settled(op, installed, at.Running)
	if at.ready && at.pending == nil && journal == nil && phase == settled.RolledBack && !at.kept.ArchiveGone() && (ended || s.undispatched(at)) {
		entries, err := s.Updates.Entries(at.Root, op)
		if err != nil {
			return nil, unknown
		}
		if settled.Untouched(entries) {
			return nil, s.refuse(at, op)
		}
	}
	if !ended {
		return nil, delivery.Uncertain(settled.HelperUnconfirmed)
	}
	if phase == "" {
		return nil, delivery.Uncertain(settled.IdentityMismatch)
	}
	if back := at.pending; back != nil && journal != nil && journal.Phase == back.Prior && back.InstalledBefore != nil && *back.InstalledBefore == *installed {
		if s.Updates.KeepExit(at.Root, *back) != nil {
			return nil, unknown
		}
	}
	// Whoever changed any of it meanwhile knows more than this start.
	again, err := s.installed(ctx, at, op)
	if err != nil {
		return nil, err
	}
	now, err := s.Updates.Journal(at.Root, op)
	if err != nil {
		return nil, unread(err)
	}
	if again == nil || *again != *installed || (now == nil) != (journal == nil) || now != nil && now.Phase != journal.Phase || !gone() {
		return nil, delivery.Uncertain(settled.IdentityMismatch)
	}
	return s.close(ctx, at, op, journal, phase)
}

// undispatched is whether an operation that names no process is older than the
// last start of the Mac.
func (s *Service) undispatched(at *start) bool {
	boot, known := s.Processes.Booted()
	return known && settled.Undispatched(at.kept, at.record.Written, boot)
}

// refuse ends a restart that did not begin as that of a helper which refused it. The
// refusal stays, and holds the update for the owner at every later start.
func (s *Service) refuse(at *start, op release.Operation) error {
	at.kept.Operation, at.kept.Named, at.kept.Helper, at.kept.Preparation = nil, true, nil, &op
	if s.Updates.KeepRefusal(at.Root, op, settled.NotStarted) != nil || s.keep(at) != nil {
		return delivery.Uncertain(settled.Unavailable)
	}
	return s.withdraw(at, op, settled.AtStartup)
}

// close writes how a restart ended. The record it began with goes last.
func (s *Service) close(ctx context.Context, at *start, op release.Operation, journal *release.Journal, phase string) (*SettleResult, error) {
	unknown := delivery.Uncertain(settled.Unavailable)
	// A history that cannot be kept holds no update back.
	s.archive(at.Root, op)
	if journal == nil || journal.Phase != phase {
		if s.Updates.KeepJournal(at.Root, journal, op, phase) != nil {
			return nil, unknown
		}
	}
	gaveUp := !at.kept.ArchiveGone()
	if gaveUp {
		if _, err := s.Reclaim(ctx, ReclaimCommand{Root: at.Root, ID: at.kept.ID, Handle: at.kept.Handle, Manifest: at.manifest}); err != nil {
			return nil, delivery.Uncertain(settled.ArchiveUnconfirmed)
		}
		at.kept.GivenUp = true
	}
	// A receipt that says all this already stays as it is, with its time.
	if at.receipt != nil && at.pending == nil && !gaveUp && at.receipt.Phase == phase && at.receipt.Running == at.Running.BuildID {
		if _, raw, err := s.Updates.Receipt(at.Root); err != nil || !bytes.Equal(raw, at.raw) {
			return nil, delivery.Uncertain(settled.IdentityMismatch)
		}
	} else {
		now, _ := s.Clock.Milliseconds()
		if s.Updates.KeepReceipt(at.Root, settled.Receipt{Kept: at.kept, Phase: phase, Running: at.Running.BuildID}, now) != nil {
			return nil, unknown
		}
	}
	if at.ready && s.dropReady(ctx, at) != nil || at.pending != nil && s.dropRestore(ctx, at) != nil {
		return nil, unknown
	}
	result := &SettleResult{Outcome: Idle}
	if at.ready && at.pending == nil {
		result.Outcome, result.Phase = Ended, phase
	}
	if phase != settled.Completed {
		result.Declined = op.Target.BuildID
	}
	return result, nil
}

// archive keeps the receipt of the update before this one with its operation.
func (s *Service) archive(root string, next release.Operation) {
	if before, raw, err := s.Updates.Receipt(root); err == nil && before != nil && before.Precedes(next) {
		_ = s.Updates.Archive(root, *before.Operation, raw)
	}
}

// offer checks an update that nothing was done with, and says that it is ready.
func (s *Service) offer(ctx context.Context, at *start) (*SettleResult, error) {
	unknown := delivery.Uncertain(delivery.StagingUnknown)
	if at.Source == nil {
		return &SettleResult{Outcome: Asked}, nil
	}
	if at.Source.Digest == "" {
		return nil, delivery.Uncertain(settled.SourceUnconfirmed)
	}
	at.Running.Artifact = at.Source.Digest
	kept, _ := selection.Readmit(at.kept.Saved(), s.Pin)
	if at.ready && kept.Superseded(at.Running, at.intent != nil) {
		if _, err := s.Reclaim(ctx, ReclaimCommand{Root: at.Root, ID: at.kept.ID, Handle: at.kept.Handle, Manifest: at.manifest}); err != nil {
			return nil, delivery.Uncertain(settled.ArchiveUnconfirmed)
		}
		if s.dropReady(ctx, at) != nil {
			return nil, delivery.Uncertain(settled.Unavailable)
		}
		return &SettleResult{Outcome: Idle}, nil
	}
	if refusal := kept.Offered(at.Running); refusal != "" {
		return nil, delivery.Uncertain(delivery.Code(refusal))
	}
	// What an earlier check left unpacked may still be at work, and one more beside
	// it could not be told from it.
	if len(s.cleanup.Kept) > 0 || s.cleanup.Incomplete() {
		return nil, delivery.Uncertain(delivery.ExtractionUnconfirmed)
	}
	if _, err := s.Verify(ctx, VerifyCommand{Root: at.Root, ID: at.kept.ID, Handle: at.kept.Handle, Manifest: at.manifest, Image: at.Source.Image}); err != nil {
		return nil, unverified(err)
	}
	if _, err := s.Discard(ctx, DiscardCommand{Handle: at.kept.Handle}); err != nil {
		return nil, unknown
	}
	// The record and the package together prove that the download was complete, even
	// if its own record outlived it.
	if at.intent != nil && s.Records.SettlePair(at.Root, at.intentDigest, at.record.Digest, s.owner) != nil {
		return nil, unknown
	}
	result := &SettleResult{Outcome: Offered, Handle: at.kept.Handle, ID: at.kept.ID, Record: at.record.Digest, Manifest: at.kept.Manifest}
	if refused, err := s.Updates.Refused(at.Root, at.target()); err != nil {
		return nil, delivery.Uncertain(settled.Unavailable)
	} else if refused {
		result.BlockedBy = settled.HelperNotStarted
	}
	if at.kept.Notes != nil {
		result.Notes = *at.kept.Notes
	}
	return result, nil
}

// unverified is why a kept package is not offered. A disk without room and a check
// that is in the way say nothing against the package.
func unverified(err error) error {
	code := settled.PackageInvalid
	var failure *delivery.Failure
	switch {
	case !errors.As(err, &failure) || failure.Unknown:
		code = delivery.StagingUnknown
	case failure.Reason == string(download.ReasonCapacity):
		code = settled.VerificationBlocked
	case failure.Reason == string(download.ReasonDisk):
		code = delivery.NoRoom
	}
	return delivery.Uncertain(code)
}
