package install

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
	installdomain "github.com/legrch/farol/modules/release/domain/install"
	"github.com/legrch/farol/modules/release/infra/native/appidentity"
	"github.com/legrch/farol/modules/release/infra/native/apptree"
	"github.com/legrch/farol/modules/release/infra/native/installmove"
)

// placement holds the evidence (the staged bundle's parent), the staged
// bundle and the applications directory.
type placement struct{ parent, stage, applications *os.File }

// OpenPlacement opens the evidence, the staged bundle and the applications
// directory in that order without following links, and closes what it opened
// when a later one is unavailable.
func (f Files) OpenPlacement(evidence, staged string) (port.InstallPlacement, error) {
	parent, err := openDirectory(evidence)
	if err != nil {
		return nil, err
	}
	stage, err := openDirectory(staged)
	if err != nil {
		parent.Close()
		return nil, err
	}
	applications, err := openDirectory(f.applicationsDirectory())
	if err != nil {
		stage.Close()
		parent.Close()
		return nil, err
	}
	return &placement{parent: parent, stage: stage, applications: applications}, nil
}

func (p *placement) StageIdentity() (installdomain.Identity, error) { return identity(p.stage) }
func (p *placement) ApplicationsIdentity() (installdomain.Identity, error) {
	return identity(p.applications)
}
func (p *placement) ParentIdentity() (installdomain.Identity, error) { return identity(p.parent) }

// VerifyStage verifies the held staged tree against the manifest, with the
// release identity bound to its build version.
func (p *placement) VerifyStage(ctx context.Context, m installdomain.Manifest) error {
	verify := func(ctx context.Context, plist, build []byte, version, buildID string) error {
		return appidentity.VerifyRelease(ctx, plist, build, version, buildID, m.BuildVersion)
	}
	v, err := apptree.New(p.parent, p.stage, "staged.app", apptree.Expected{TreeSHA256: m.ArtifactSha256, Version: m.Version, BuildID: m.BuildID}, verify)
	if err != nil {
		return err
	}
	_, err = v.Verify(ctx)
	return err
}

// Prepare prepares the one rename of staged.app from the held evidence into
// Farol.app in the held applications directory. A fence refusal becomes a
// certain move Failure with the refusal's code.
func (p *placement) Prepare(parent, stage, applications installdomain.Identity, until time.Time, fence func(context.Context) error) (port.InstallMove, error) {
	left := installmove.Location{Parent: installmove.Directory{File: p.parent, Identity: installmove.Identity(parent), Kind: installmove.OwnedParent}, Name: "staged.app"}
	right := installmove.Location{Parent: installmove.Directory{File: p.applications, Identity: installmove.Identity(applications), Kind: installmove.SharedApplicationsParent}, Name: "Farol.app"}
	operation, err := installmove.PrepareRename(left, right, installmove.Identity(stage), until, certain(fence))
	if err != nil {
		return nil, err
	}
	return move{operation: operation}, nil
}

// certain turns every fence refusal into a certain Failure: each precedes the
// namespace operation. The move may still promote pin-cleanup uncertainty.
func certain(fence func(context.Context) error) installmove.Fence {
	return func(ctx context.Context) error {
		if e := fence(ctx); e != nil {
			return &installmove.Failure{Code: e.Error()}
		}
		return nil
	}
}

// VerifyInstalled verifies the installed tree in the held applications
// directory and its signatures. Every failure is an unknown result.
func (p *placement) VerifyInstalled(ctx context.Context, slot string, m installdomain.Manifest) error {
	app, err := openDirectory(slot)
	if err != nil {
		return installdomain.New(installdomain.ResultUnknown)
	}
	defer app.Close()
	v, err := apptree.New(p.applications, app, "Farol.app", apptree.Expected{TreeSHA256: m.ArtifactSha256, Version: m.Version, BuildID: m.BuildID}, appidentity.Verify)
	if err != nil {
		return installdomain.New(installdomain.ResultUnknown)
	}
	if _, err = v.Verify(ctx); err != nil {
		return installdomain.New(installdomain.ResultUnknown)
	}
	if verifySignatures(ctx, slot) != nil {
		return installdomain.New(installdomain.ResultUnknown)
	}
	return nil
}

// Close closes the applications directory, the staged bundle and the
// evidence, in that order.
func (p *placement) Close() error {
	return errors.Join(p.applications.Close(), p.stage.Close(), p.parent.Close())
}

// move is one prepared namespace move.
type move struct{ operation *installmove.Operation }

// Run makes the move and returns its error unchanged with its outcome facts.
func (m move) Run(ctx context.Context) (installdomain.MoveOutcome, error) {
	err := m.operation.Run(ctx)
	return outcome(err), err
}

// outcome reads a move error's facts. installmove returns bare context
// cancellation only before dispatch; cancellation after a native attempt is
// wrapped in an uncertain Failure.
func outcome(err error) installdomain.MoveOutcome {
	if err == nil {
		return installdomain.MoveOutcome{}
	}
	result := installdomain.MoveOutcome{Canceled: errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)}
	var failure *installmove.Failure
	if errors.As(err, &failure) {
		result.Failure, result.Uncertain = true, failure.Uncertain
	}
	return result
}
