package delivery

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// DownloadCommand names the found release by its build, and the image that judges
// its package. Received is told the bytes so far and Verifying once, when the
// archive is there: from then on a caller that gives up only loses the package.
type DownloadCommand struct {
	local         bool
	Root, BuildID string
	Image         delivery.Image
	Received      func(bytes int64)
	Verifying     func()
}

// DownloadResult is the verified package. It stays unpacked until Retain or
// Discard.
type DownloadResult struct{ Handle, ID string }

// Download brings the found release in. Its record and its folder exist before
// anything is asked, so that a crash at any point leaves something a later start
// can judge. After a known failure nothing is left of it.
func (s *Service) Download(ctx context.Context, command DownloadCommand) (*DownloadResult, error) {
	chosen := s.candidate
	if chosen == nil || chosen.Manifest.BuildID != command.BuildID {
		return nil, delivery.Refuse(delivery.CandidateMissing)
	}
	return s.acquire(ctx, command, chosen.Manifest, chosen.Notes, func(folder string, archive download.Archive) (string, error) {
		return s.Archives.Bring(ctx, folder, chosen.ArchiveAsset.URL, archive, command.Received)
	})
}

type transferArchive func(string, download.Archive) (string, error)

// acquire reserves the intent and verifies the result regardless of its source.
func (s *Service) acquire(ctx context.Context, command DownloadCommand, m selection.Manifest, notes string, bring transferArchive) (*DownloadResult, error) {
	if s.opened != nil {
		return nil, &delivery.Failure{Code: delivery.PackageRefused, Reason: string(download.ReasonHandle)}
	}
	// A record that is there is all that names the folder of its download. It is
	// Reconcile's, and never written over.
	if pending, err := s.Records.Pending(command.Root); err != nil || pending != nil {
		return nil, delivery.Uncertain(delivery.StagingUnknown)
	}
	if err := s.follows(command.Root, command.Image, m); err != nil {
		return nil, err
	}
	producer, err := s.Processes.Self(ctx)
	if err != nil {
		return nil, delivery.Refuse(delivery.ProducerUnidentified)
	}
	made := &delivery.Folder{Step: delivery.Downloading, ID: s.ID(), Producer: producer}
	intent := delivery.Intent{BuildID: m.BuildID, ArchiveSHA256: m.ArchiveSha256, Folder: made}
	if err := s.allocate(command.Root, intent, command.local); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, s.release(command, intent, delivery.Refuse(delivery.Cancelled))
	}
	handle, unpacked, err := s.receive(ctx, command, intent, bring, m)
	if err != nil {
		return nil, s.release(command, intent, err)
	}
	s.opened = &opened{intent: intent, root: command.Root, handle: handle, id: made.ID, release: m, notes: notes, extraction: unpacked}
	return &DownloadResult{Handle: handle, ID: made.ID}, nil
}

// allocate writes the record, makes the folder and writes which one it is.
func (s *Service) allocate(root string, intent delivery.Intent, local bool) error {
	begin := s.Records.Begin
	if local {
		begin = s.Fresh.ReserveNew
	}
	made := intent.Folder
	err := begin(root, intent)
	if err == nil {
		var identity delivery.Identity
		if identity, err = s.Folders.Make(root, made.Name()); err == nil {
			made.Identity = &identity
			err = begin(root, intent)
		}
	}
	if err == nil {
		return nil
	}
	if local {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	// Nothing was asked and no child was started, so what is there is this
	// call's own and empty.
	if s.Folders.Drop(root, made.Name()) != nil {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	pending, unread := s.Records.Pending(root)
	if unread != nil {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	if pending != nil && pending.Folder != nil && pending.Folder.ID == made.ID && s.Records.Settle(root) != nil {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	return s.unwritten(err)
}

func (s *Service) unwritten(err error) *delivery.Failure {
	if s.Records.NoRoom(err) {
		return delivery.Refuse(delivery.NoRoom)
	}
	return delivery.Refuse(delivery.FolderUnavailable)
}

// receive downloads and verifies in the folder of the intent.
func (s *Service) receive(ctx context.Context, command DownloadCommand, intent delivery.Intent, bring transferArchive, m selection.Manifest) (string, client.PackageExtraction, error) {
	in := folder(command.Root, intent.Folder.ID)
	handle, err := bring(in, archiveOf(m))
	if err != nil {
		return "", nil, failureOf(err)
	}
	if command.Verifying != nil {
		command.Verifying()
	}
	// A child may leave something in the folder from here on, so the record says
	// so first.
	intent.Folder.Step = delivery.Verifying
	begin := s.Records.Begin
	if command.local {
		begin = s.Fresh.ReserveNew
	}
	if err := begin(command.Root, intent); err != nil {
		if command.local {
			return "", nil, delivery.Uncertain(delivery.StagingUnknown)
		}
		return "", nil, s.unwritten(err)
	}
	// The records may have changed while the archive came in.
	if err := s.follows(command.Root, command.Image, m); err != nil {
		return "", nil, err
	}
	s.Image.Select(command.Image)
	_, unpacked, err := s.Packages.Open(ctx, in, handle, m)
	if err != nil {
		return "", nil, failureOf(err)
	}
	return handle, unpacked, nil
}

// release takes back what a download made and returns why it failed. A failure
// that is unknown leaves everything for a later start.
func (s *Service) release(command DownloadCommand, intent delivery.Intent, why error) error {
	root, made := command.Root, intent.Folder
	var failure *delivery.Failure
	if !errors.As(why, &failure) || failure.Unknown {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	settle := s.Records.Settle
	retire := s.Folders.Retire
	if command.local {
		_, digest, err := s.Records.PendingRecord(root)
		if err != nil || !s.owner.Current(s.priorRoot()) || !s.Fresh.OwnsNew(root, intent) {
			return delivery.Uncertain(delivery.StagingUnknown)
		}
		retire = s.Folders.GuardFolders(s.owner, digest).Retire
		settle = func(root string) error { return s.Fresh.SettleNew(root, intent, "", s.owner) }
	}
	// Everything this call started has ended, which is what allows it to remove
	// the folder without a cleanup having judged it.
	if retire(root, made.Name(), *made.Identity) != nil || settle(root) != nil {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	return failure
}
