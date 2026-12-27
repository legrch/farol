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
	if ctx.Err() != nil {
		return nil, delivery.Refuse(delivery.Cancelled)
	}
	leave, err := s.enter(ctx, command.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	if s.Fresh == nil || s.Records.Offered(command.Root) {
		return nil, delivery.Uncertain(delivery.StagingUnknown)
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
	fresh := s.Fresh.ForOwner(s.owner)
	made := intent.Folder
	begin := fresh.ReserveNew
	err := begin(root, intent)
	if err == nil {
		var identity delivery.Identity
		initialDigest := fresh.OwnedDigest(root, intent)
		if initialDigest == "" || !s.owner.Current(s.priorRoot()) {
			return delivery.Uncertain(delivery.StagingUnknown)
		}
		if identity, err = s.Folders.GuardFolders(s.owner, initialDigest, "").Make(root, made.Name()); err == nil {
			made.Identity = &identity
			err = begin(root, intent)
		} else if found, unseen := s.Folders.Look(root, made.Name()); unseen != nil || found != nil {
			// The folder can be there although making it failed. Its record is
			// all that leads a later start to it.
			return delivery.Uncertain(delivery.StagingUnknown)
		}
	}
	if err == nil {
		if !s.owner.Current(s.priorRoot()) || fresh.OwnedDigest(root, intent) == "" {
			return delivery.Uncertain(delivery.StagingUnknown)
		}
		return nil
	}
	if local {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	// A failed allocation can have left either the initial intent or its
	// successor. Never remove a folder when its creation was not confirmed.
	pending, digest, unread := s.Records.PendingRecord(root)
	if unread != nil || !s.owner.Current(s.priorRoot()) {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	if pending != nil {
		prior := *made
		prior.Identity = nil
		initial := intent
		initial.Folder = &prior
		if digest == "" || (fresh.OwnedDigest(root, initial) != digest && fresh.OwnedDigest(root, intent) != digest) {
			return delivery.Uncertain(delivery.StagingUnknown)
		}
		if made.Identity != nil && s.Folders.GuardFolders(s.owner, digest, "").Drop(root, made.Name()) != nil {
			return delivery.Uncertain(delivery.StagingUnknown)
		}
		if s.Records.SettlePair(root, digest, "", s.owner) != nil {
			return delivery.Uncertain(delivery.StagingUnknown)
		}
	} else if made.Identity != nil {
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
	fresh := s.Fresh.ForOwner(s.owner)
	if err := fresh.ReserveNew(command.Root, intent); err != nil {
		if command.local {
			return "", nil, delivery.Uncertain(delivery.StagingUnknown)
		}
		if fresh.OwnedDigest(command.Root, intent) == "" {
			intent.Folder.Step = delivery.Downloading
		}
		return "", nil, s.unwritten(err)
	}
	if !s.owner.Current(s.priorRoot()) || fresh.OwnedDigest(command.Root, intent) == "" {
		return "", nil, delivery.Uncertain(delivery.StagingUnknown)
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
	digest := s.Fresh.OwnedDigest(root, intent)
	if digest == "" || !s.owner.Current(s.priorRoot()) {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	if s.Folders.GuardFolders(s.owner, digest, "").Retire(root, made.Name(), *made.Identity) != nil || s.Fresh.SettleNew(root, intent, "", s.owner) != nil {
		return delivery.Uncertain(delivery.StagingUnknown)
	}
	return failure
}
