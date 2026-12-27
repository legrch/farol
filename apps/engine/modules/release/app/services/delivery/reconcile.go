package delivery

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
)

// CleanupCommand names the update root of the profile. Only the one owner of the
// profile may give it.
type CleanupCommand struct{ Root string }

// CleanupResult is what was found and what is left.
type CleanupResult struct{ Report lease.Report }

// Cleanup removes what ended processes left unpacked. It is the first thing after
// a start.
func (s *Service) Cleanup(ctx context.Context, command CleanupCommand) (*CleanupResult, error) {
	report := s.Packages.CleanUp(ctx, command.Root)
	s.cleanup = &report
	return &CleanupResult{Report: report}, nil
}

// ReconcileCommand names the update root of the profile.
type ReconcileCommand struct{ Root string }

// ReconcileResult is empty: nothing of the interrupted download is left but the
// record that there was one.
type ReconcileResult struct{}

// Reconcile ends a download that an ended process left behind. A download whose
// producer may still work, or whose folder may hold something that was not
// judged, stays with its record.
func (s *Service) Reconcile(ctx context.Context, command ReconcileCommand) (*ReconcileResult, error) {
	leave, err := s.enter(ctx, command.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	intent, digest, err := s.Records.PendingRecord(command.Root)
	if err != nil || intent == nil || s.Records.Offered(command.Root) {
		return nil, delivery.Uncertain(delivery.StagingUnknown)
	}
	return s.reconcile(ctx, command, intent, digest, "")
}

// reconcile ends it. ready is the digest of the offer beside it, empty for none:
// the record of the download goes only while that is still so.
func (s *Service) reconcile(ctx context.Context, command ReconcileCommand, intent *delivery.Intent, digest, ready string) (*ReconcileResult, error) {
	if intent == nil {
		return nil, delivery.Uncertain(delivery.StagingUnknown)
	}
	if !intent.Folder.Claimable() || !s.Processes.Ended(ctx, intent.Folder.Producer.PID, intent.Written) {
		return nil, delivery.Uncertain(delivery.ProducerUnconfirmed)
	}
	if err := s.remove(ctx, command.Root, *intent.Folder, digest, ready); err != nil {
		return nil, err
	}
	now, _ := s.Clock.Milliseconds()
	if s.Records.InterruptPending(command.Root, *intent, now, s.owner, digest, ready) != nil || s.Records.SettlePair(command.Root, digest, ready, s.owner) != nil {
		return nil, delivery.Uncertain(delivery.StagingUnknown)
	}
	return &ReconcileResult{}, nil
}

// remove takes the folder of an ended download away, or what is left of it under
// the name it has while it is removed. Either goes only if the cleanups read
// everything, kept nothing in it, and saw the very folder the record names. A
// second cleanup cannot see that the first one did not finish, so both must have.
func (s *Service) remove(ctx context.Context, root string, made delivery.Folder, digest, ready string) error {
	folders := s.Folders.GuardFolders(s.owner, digest, ready)
	unconfirmed := delivery.Uncertain(delivery.ExtractionUnconfirmed)
	unknown := delivery.Uncertain(delivery.StagingUnknown)
	if s.cleanup == nil || s.cleanup.Incomplete() {
		return unconfirmed
	}
	report := s.Packages.CleanUp(ctx, root)
	if report.Incomplete() || report.Root == nil {
		return unconfirmed
	}
	if ctx.Err() != nil || !s.owner.Current(report.Root) || s.Records.Offered(root) != (ready != "") {
		return unknown
	}
	// The record says which folder it was. From here on the identity that was
	// found counts, whole: within this boot nothing of it may differ.
	cleared := func(name string, is delivery.Identity) bool {
		place, present, known := delivery.Cleared(report, root, root+"/"+name)
		return known && present && is.Is(place)
	}
	removing := made.Name() + delivery.RemovingSuffix
	left, err := s.Folders.Look(root, removing)
	if err != nil {
		return unknown
	}
	if left != nil {
		if !made.Identity.Names(left.Identity, report.Root.Device) {
			return delivery.Uncertain(delivery.FolderDisplaced)
		}
		if !cleared(removing, left.Identity) {
			return unconfirmed
		}
		if folders.Remove(root, removing, left.Identity) != nil {
			return unknown
		}
	}
	found, err := s.Folders.Look(root, made.Name())
	switch {
	case err != nil:
		return unknown
	case found == nil:
		return nil
	case !found.Private:
		return unknown
	case made.Identity == nil:
		// A folder that was made and never recorded holds nothing.
		if folders.Drop(root, made.Name()) != nil {
			return unknown
		}
		return nil
	case !made.Identity.Names(found.Identity, report.Root.Device):
		return delivery.Uncertain(delivery.FolderChanged)
	case !cleared(made.Name(), found.Identity):
		return unconfirmed
	}
	return failed(folders.Retire(root, made.Name(), found.Identity))
}

// failed is nil, the failure that the folders name, or an unknown one.
func failed(err error) error {
	var failure *delivery.Failure
	switch {
	case err == nil:
		return nil
	case errors.As(err, &failure):
		return failure
	}
	return delivery.Uncertain(delivery.StagingUnknown)
}
