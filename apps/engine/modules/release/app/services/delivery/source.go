package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

type ImportCommand struct {
	Start    SettleCommand
	Path     string
	Manifest []byte
}

type ImportResult struct {
	Record, ID, Handle string
	Manifest           selection.Manifest
}

// Import is for the explicit closed-owner operation after startup recovery.
// It neither replaces a prior ready update nor creates a network candidate.
func (s *Service) Import(ctx context.Context, command ImportCommand) (*ImportResult, error) {
	return s.importChecked(ctx, command, nil)
}

func (s *Service) importChecked(ctx context.Context, command ImportCommand, vacant func() bool) (*ImportResult, error) {
	start := command.Start
	m, ok := selection.ReadPublished(command.Manifest, s.Pin)
	if !ok || command.Path == "" || start.Source == nil || start.Source.Digest == "" || start.Slot == "" || start.Source.Image.Slot != start.Slot || m.Channel != start.Running.Channel || !start.Running.Installed.Precedes(m) || s.Fresh == nil || s.Local == nil {
		return nil, delivery.Refuse(delivery.PackageRefused)
	}
	chosen := *start.Source
	start.Source = &chosen
	target, known := s.Image.(client.ImportImage)
	if !known || !target.Approves(ctx, chosen.Image, m) {
		return nil, delivery.Refuse(delivery.PackageRefused)
	}
	leave, err := s.enter(ctx, start.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	unknown := delivery.Uncertain(delivery.StagingUnknown)
	source := release.Build{Version: start.Running.Version, BuildID: start.Running.BuildID, Digest: start.Source.Digest}
	admitted := func() bool {
		if ctx.Err() != nil || !s.owner.Current(s.priorRoot()) {
			return false
		}
		same, err := s.Slot.Holds(ctx, start.Slot, source)
		if err != nil || !same {
			return false
		}
		if marker, err := s.Updates.Marker(start.Root); err != nil || marker != nil {
			return false
		}
		if restore, err := s.Updates.Restore(start.Root); err != nil || restore != nil {
			return false
		}
		return !s.Records.Offered(start.Root) && ctx.Err() == nil && s.owner.Current(s.priorRoot())
	}
	if !admitted() || vacant != nil && (!vacant() || ctx.Err() != nil || !s.owner.Current(s.priorRoot())) {
		return nil, unknown
	}
	got, err := s.acquire(ctx, DownloadCommand{local: true, Root: start.Root, Image: start.Source.Image}, m, "", func(folder string, archive download.Archive) (string, error) {
		return s.Local.BringLocal(ctx, folder, command.Path, archive)
	})
	if err != nil {
		return nil, err
	}
	// A missing acknowledgement leaves the extraction for startup.
	held := s.opened
	held.preparing = true
	if !admitted() || s.follows(start.Root, start.Source.Image, m) != nil {
		return nil, unknown
	}
	pending, err := s.Records.Pending(start.Root)
	if err != nil || pending == nil || !pending.For(m) || pending.Folder == nil || pending.Folder.ID != got.ID || pending.Folder.Identity == nil || !held.extraction.SameBundle() {
		return nil, unknown
	}
	found, err := s.Folders.Look(start.Root, pending.Folder.Name())
	if err != nil || found == nil || !found.Private || found.Identity != *pending.Folder.Identity || ctx.Err() != nil || !s.owner.Current(s.priorRoot()) {
		return nil, unknown
	}
	pin, err := held.extraction.PinArchive(ctx)
	if err != nil || pin == nil {
		return nil, unknown
	}
	defer pin.Close()
	if !target.Approves(ctx, chosen.Image, m) || !admitted() || !held.extraction.SameBundle() || !pin.Unchanged() {
		return nil, unknown
	}
	record, err := s.Fresh.ForOwner(s.owner).OfferNew(start.Root, delivery.Ready{Handle: got.Handle, ID: got.ID, Manifest: m}, held.intent)
	if err != nil || record == "" || !pin.Unchanged() || !target.Retains(ctx) {
		return nil, delivery.Uncertain(delivery.ReadyUnknown)
	}
	if !s.owner.Current(s.priorRoot()) || s.discard() != nil || !s.owner.Current(s.priorRoot()) || !pin.Unchanged() || !target.Retains(ctx) {
		return nil, unknown
	}
	if s.Fresh.SettleNew(start.Root, held.intent, record, s.owner) != nil || !pin.Unchanged() || !target.Retains(ctx) {
		return nil, unknown
	}
	return &ImportResult{Record: record, ID: got.ID, Handle: got.Handle, Manifest: m}, nil
}
