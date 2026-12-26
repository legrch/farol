// Package verify unpacks a kept archive and says whether it is the package of its
// release. A package that is not leaves nothing behind.
package verify

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
)

// Service verifies packages. It remembers none: after a restart the archive is
// verified again.
type Service struct{ stage client.PackageStage }

// New composes the service.
func New(stage client.PackageStage) *Service { return &Service{stage: stage} }

// VerifyCommand names a kept archive in the private directory of its download,
// and the release it has to be.
type VerifyCommand struct {
	Root, Handle string
	Manifest     selection.Manifest
}

// VerifyResult is the verified package. App is its bundle. The folder stays until
// the caller removes the package.
type VerifyResult struct {
	App     string
	Package client.PackageExtraction
}

// Verify returns the package or a *download.Failure. After a failure the folder
// it was unpacked in is gone; when that could not be established the failure is
// unknown.
func (s *Service) Verify(ctx context.Context, command VerifyCommand) (*VerifyResult, error) {
	m := command.Manifest
	extraction, err := s.stage.Begin(ctx, command.Root, command.Handle, download.Archive{Size: m.ArchiveSize, SHA256: m.ArchiveSha256})
	if err != nil {
		return nil, err
	}
	defer extraction.Close()
	if err := judge(ctx, extraction, m); err != nil {
		if left := extraction.Remove(); left != nil {
			return nil, left
		}
		return nil, err
	}
	return &VerifyResult{App: extraction.Root() + "/" + verification.App, Package: extraction}, nil
}

func judge(ctx context.Context, extraction client.PackageExtraction, m selection.Manifest) error {
	mismatch := download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	root := extraction.Root()
	output, err := extraction.Extract(ctx)
	if err != nil {
		return err
	}
	if !verification.Extracted(output, root+"/"+verification.App, root+"/"+verification.Artifact) {
		return mismatch
	}
	if err := extraction.PinBundle(); err != nil {
		return err
	}
	artifact, err := extraction.Document(verification.Artifact, verification.MaxDocumentBytes, "")
	if err != nil {
		return err
	}
	engine, ok := verification.Claims(artifact, m)
	if !ok {
		return mismatch
	}
	if engine {
		manifest, err := extraction.Document(verification.Manifest, verification.MaxDocumentBytes, "")
		if err != nil {
			return err
		}
		digest, ok := verification.CoreDigest(manifest)
		if !ok {
			return mismatch
		}
		core, err := extraction.Document(verification.Core, verification.MaxCoreBytes, digest)
		if err != nil {
			return err
		}
		if !verification.CoreClaims(manifest, core, m) {
			return mismatch
		}
	}
	measured, err := extraction.Measure(ctx, m)
	if err != nil {
		return err
	}
	if !verification.Measured(measured, m) || !extraction.SameBundle() {
		return mismatch
	}
	return nil
}

// CleanupCommand names the update root of the profile.
type CleanupCommand struct{ Root string }

// CleanupResult is what was found there and what is left.
type CleanupResult struct{ Report lease.Report }

// Cleanup removes the packages that ended processes left unpacked.
func (s *Service) Cleanup(ctx context.Context, command CleanupCommand) (*CleanupResult, error) {
	return &CleanupResult{Report: s.stage.Cleanup(ctx, command.Root)}, nil
}

// Packages is the verification as the owner of an update asks for it.
type Packages struct{ Service *Service }

var _ capability.DeliveryPackages = Packages{}

// Open verifies the package; the caller removes what is unpacked.
func (p Packages) Open(ctx context.Context, folder, handle string, manifest selection.Manifest) (string, client.PackageExtraction, error) {
	verified, err := p.Service.Verify(ctx, VerifyCommand{Root: folder, Handle: handle, Manifest: manifest})
	if err != nil {
		return "", nil, err
	}
	return verified.App, verified.Package, nil
}

// CleanUp removes what ended processes left unpacked under root.
func (p Packages) CleanUp(ctx context.Context, root string) lease.Report {
	return p.Service.stage.Cleanup(ctx, root)
}
