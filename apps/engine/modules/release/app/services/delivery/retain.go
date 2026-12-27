package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// RetainCommand names the package that Download returned.
type RetainCommand struct{ Root, Handle string }

// RetainResult is the digest of the record of the ready update.
type RetainResult struct{ Record string }

// Retain records the downloaded update as ready. The archive stays and is
// verified again before it is installed; the unpacked package goes.
func (s *Service) Retain(ctx context.Context, command RetainCommand) (*RetainResult, error) {
	held := s.opened
	if held == nil || held.preparing || held.id == "" || held.root != command.Root || held.handle != command.Handle {
		return nil, delivery.Uncertain(delivery.StagingUnknown)
	}
	unknown := delivery.Uncertain(delivery.StagingUnknown)
	if ctx.Err() != nil {
		return nil, delivery.Refuse(delivery.Cancelled)
	}
	if s.Fresh == nil {
		return nil, unknown
	}
	leave, err := s.enter(ctx, held.root)
	if err != nil {
		return nil, err
	}
	defer leave()
	current := func() bool { return ctx.Err() == nil && s.owner.Current(s.priorRoot()) }
	record, err := s.Fresh.ForOwner(s.owner).OfferNew(held.root, delivery.Ready{Handle: held.handle, ID: held.id, Manifest: held.release, Notes: held.notes}, held.intent)
	if err == nil {
		if record == "" || !current() || s.discard() != nil || !current() || s.Fresh.SettleNew(held.root, held.intent, record, s.owner) != nil || !current() {
			return nil, unknown
		}
		return &RetainResult{Record: record}, nil
	}
	// A write whose answer was lost may have taken place. Unless the record is
	// certainly not there, the archive belongs to it.
	if s.Records.Offered(held.root) {
		return nil, delivery.Uncertain(delivery.ReadyUnknown)
	}
	pending, digest, unread := s.Records.PendingRecord(held.root)
	if unread != nil || pending == nil || pending.Folder == nil || !current() || digest == "" || s.Fresh.OwnedDigest(held.root, held.intent) != digest || !pending.For(held.release) || pending.Folder.ID != held.id || pending.Folder.Identity == nil || s.discard() != nil {
		return nil, unknown
	}
	if !current() || digest == "" || s.Fresh.OwnedDigest(held.root, held.intent) != digest || s.Folders.GuardFolders(s.owner, digest, "").Retire(held.root, pending.Folder.Name(), *pending.Folder.Identity) != nil || s.Fresh.SettleNew(held.root, held.intent, "", s.owner) != nil || !current() {
		return nil, unknown
	}
	if s.Records.NoRoom(err) {
		return nil, delivery.Refuse(delivery.NoRoom)
	}
	return nil, delivery.Refuse(delivery.ReadyFailed)
}

// DiscardCommand names a package by its archive.
type DiscardCommand struct{ Handle string }

// DiscardResult is empty: nothing of it is unpacked any more.
type DiscardResult struct{}

// Discard removes the unpacked package and keeps its archive.
func (s *Service) Discard(ctx context.Context, command DiscardCommand) (*DiscardResult, error) {
	if s.opened != nil && s.opened.handle == command.Handle {
		if s.opened.preparing {
			return nil, delivery.Uncertain(delivery.StagingUnknown)
		}
		if s.owner == nil {
			leave, err := s.enter(ctx, s.opened.root)
			if err != nil {
				return nil, err
			}
			defer leave()
		}
		if err := s.discard(); err != nil {
			return nil, err
		}
	}
	return &DiscardResult{}, nil
}

// discard fences the updates when the package could not be removed.
func (s *Service) discard() error {
	held := s.opened
	s.opened = nil
	if held.extraction.Remove() == nil {
		return nil
	}
	// Without the fence the lease still says what is there; nothing is undone.
	if s.owner != nil && s.owner.Current(s.priorRoot()) {
		_ = s.Records.FenceOwned(held.root, held.handle, s.owner)
	}
	return delivery.Uncertain(delivery.StagingUnknown)
}
