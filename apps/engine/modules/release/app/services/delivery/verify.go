package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// VerifyCommand names a ready update of this or an earlier start. ID is empty for
// an archive that lies in the update root itself.
type VerifyCommand struct {
	Root, ID, Handle string
	Manifest         selection.Manifest
	Image            delivery.Image
}

// VerifyResult is where the application of the package is, until Discard.
type VerifyResult struct{ App string }

// Verify unpacks a kept archive again and judges it again.
func (s *Service) Verify(ctx context.Context, command VerifyCommand) (*VerifyResult, error) {
	if s.opened != nil {
		return nil, &delivery.Failure{Code: delivery.PackageRefused, Reason: string(download.ReasonHandle)}
	}
	if err := s.follows(command.Root, command.Image, command.Manifest); err != nil {
		return nil, err
	}
	s.Image.Select(command.Image)
	app, unpacked, err := s.Packages.Open(ctx, folder(command.Root, command.ID), command.Handle, command.Manifest)
	if err != nil {
		return nil, failureOf(err)
	}
	s.opened = &opened{root: command.Root, handle: command.Handle, id: command.ID, release: command.Manifest, extraction: unpacked,
		checked: &verifiedCopy{slot: command.Image.Slot, app: app}}
	return &VerifyResult{App: app}, nil
}

// ReclaimCommand names a kept archive that is no longer needed.
type ReclaimCommand struct {
	Root, ID, Handle string
	Manifest         selection.Manifest
}

// ReclaimResult is empty: the archive holds no bytes any more.
type ReclaimResult struct{}

// Reclaim gives the bytes of a kept archive up.
func (s *Service) Reclaim(ctx context.Context, command ReclaimCommand) (*ReclaimResult, error) {
	err := s.Archives.GiveUp(ctx, folder(command.Root, command.ID), command.Handle, archiveOf(command.Manifest))
	if err != nil {
		return nil, failureOf(err)
	}
	return &ReclaimResult{}, nil
}
