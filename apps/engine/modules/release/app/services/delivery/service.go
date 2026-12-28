// Package delivery brings one update in: from its release being found, through
// the download and the check of the package, to the record that offers it. It is
// the one owner of what lies on disk in between, and after a start it decides
// what becomes of what an earlier process left there.
//
// A service holds the state of one run of the core. Its caller runs one operation
// at a time.
package delivery

import (
	"context"
	"errors"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// Dependencies are what the service works with. ID gives a new name of 32
// hexadecimal digits.
type Dependencies struct {
	Search    capability.DeliverySearch
	Archives  capability.DeliveryArchives
	Local     capability.LocalArchives
	Fresh     repo.FreshOffers
	Packages  capability.DeliveryPackages
	Records   repo.DeliveryRecords
	Updates   repo.SettlementRecords
	Folders   repo.DeliveryFolders
	Processes client.DeliveryProcesses
	Image     client.DeliveryImage
	Slot      client.DeliverySlot
	Clock     client.UpdateClock
	ID        func() string
	// Pin is the publisher of this build.
	Pin signature.Pin
	// Live is what Launch needs beside that. Without it nothing is launched.
	Live Live
}

// Service brings updates in.
type Service struct {
	Dependencies
	// approved is Image where that is the separately approved package of a local
	// update. Without it, as on serve, nothing local is imported.
	approved client.LocalImage
	// candidate is the release the last search found.
	candidate *selection.Candidate
	// opened is the package that is unpacked now.
	opened *opened
	// cleanup is what the cleanup of this start said.
	cleanup *lease.Report
	// owner is held by the serialized filesystem command, even when its
	// caller has stopped waiting for an answer.
	owner repo.DeliveryOwner
	// spanned is the root that one command holds over all of its steps, empty
	// where every step claims it for itself.
	spanned string
}

type opened struct {
	// checked is present only after Verify, not after a download. It may
	// authorize at most one preparation while this extraction is held.
	checked          *verifiedCopy
	intent           delivery.Intent
	preparing        bool
	root, handle, id string
	release          selection.Manifest
	notes            string
	extraction       client.PackageExtraction
}

// New composes the service.
func New(dependencies Dependencies) *Service { return &Service{Dependencies: dependencies} }

// NewLocal composes the service of a local update. The approved package is also
// the image whose tools the service selects, so the two are never different
// owners.
func NewLocal(dependencies Dependencies, approved client.LocalImage) *Service {
	dependencies.Image = approved
	return &Service{Dependencies: dependencies, approved: approved}
}

// FindQuery names the installed build and the channel it follows.
type FindQuery struct {
	Installed selection.Installed
	Channel   selection.Channel
}

// FindResult is the release that updates the installed one; Candidate is nil when
// there is none.
type FindResult struct{ Candidate *selection.Candidate }

// Find searches for an update. What it finds is what Download brings in.
func (s *Service) Find(ctx context.Context, query FindQuery) (*FindResult, error) {
	s.candidate = nil
	found := s.Search.Newer(ctx, query.Installed, query.Channel)
	if found.Refusal != "" {
		return nil, &delivery.Failure{Code: delivery.CodeOf(found.Refusal), Reason: found.Reason, RetryAt: found.RetryAt}
	}
	s.candidate = found.Candidate
	return &FindResult{Candidate: found.Candidate}, nil
}

// failureOf is a failed request, download or package.
func failureOf(err error) error {
	var failed *download.Failure
	if !errors.As(err, &failed) {
		return err
	}
	return &delivery.Failure{Code: delivery.CodeOf(failed.Refusal), Reason: string(failed.Reason), RetryAt: failed.RetryAt, Unknown: failed.Unknown}
}

// follows refuses a package that may not come after the copies this profile had.
func (s *Service) follows(root string, image delivery.Image, m selection.Manifest) error {
	// Without its known name the root is of no profile, and no signed package fits.
	profile, known := strings.CutSuffix(root, "/installed-updates")
	if !known {
		profile = ""
	}
	refusal := s.Records.Publisher(root).Judge(s.Pin,
		installdomain.SignedPlace{Slot: image.Slot, Profile: profile},
		installdomain.Manifest{Version: m.Version, BuildVersion: m.BuildVersion, ArtifactSha256: m.ArtifactSha256, BuildID: m.BuildID, TeamID: m.TeamID})
	if refusal != "" {
		return &delivery.Failure{Code: delivery.PackageRefused, Reason: string(refusal)}
	}
	return nil
}

func archiveOf(m selection.Manifest) download.Archive {
	return download.Archive{Size: m.ArchiveSize, SHA256: m.ArchiveSha256}
}

// folder is the private directory of one download; older releases kept archives
// in the update root itself.
func folder(root, id string) string {
	if id == "" {
		return root
	}
	return root + "/" + delivery.FolderPrefix + id
}
