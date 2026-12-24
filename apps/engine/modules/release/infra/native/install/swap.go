package install

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	identitynative "github.com/legrch/farol/apps/engine/modules/release/infra/native/identity"
	movenative "github.com/legrch/farol/apps/engine/modules/release/infra/native/move"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	"golang.org/x/sys/unix"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// placement holds the evidence (the staged bundle's parent), the staged
// bundle and the applications directory.
type placement struct {
	parent, stage, applications *os.File
	flush                       func(*os.File) error
}

// OpenPlacement opens the evidence, the staged bundle and the applications
// directory in that order without following links, and closes what it opened
// when a later one is unavailable.
func (f Files) OpenPlacement(evidence, staged string) (client.InstallPlacement, error) {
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
	return &placement{parent: parent, stage: stage, applications: applications, flush: f.fileFlush()}, nil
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
		return identitynative.VerifyRelease(ctx, plist, build, version, buildID, m.BuildVersion)
	}
	v, err := tree.New(p.parent, p.stage, "staged.app", tree.Expected{TreeSHA256: m.ArtifactSha256, Version: m.Version, BuildID: m.BuildID}, verify)
	if err != nil {
		return err
	}
	_, err = v.Verify(ctx)
	return err
}

// writeOut flushes one file or directory to the disk with flush.
func writeOut(path string, flush func(*os.File) error) error {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	return errors.Join(flush(file), file.Close())
}

// writeTree visits the files and directories of root. Links live in their
// directory's entry and are not opened.
func writeTree(root string, visit func(path string) error) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink != 0 {
			return err
		}
		return visit(path)
	})
}

// WriteAhead writes the staged tree to the disk before the swap's limit starts.
// Its failure ends the installation: a failed write may be told only once, so
// the placement's flush before the move can succeed over data that never
// reached the disk. An absent tree has nothing to write and is left to the
// swap, which refuses it under its own code. The limit is checked between
// files; one fsync blocked in the kernel cannot be interrupted.
func (f Files) WriteAhead(staged string, until time.Time) error {
	if _, err := os.Lstat(staged); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return writeTree(staged, writeBefore(until, f.fileFlush()))
}

// writeBefore writes one path out while until has not passed.
func writeBefore(until time.Time, flush func(*os.File) error) func(string) error {
	return func(path string) error {
		if !time.Now().Before(until) {
			return context.DeadlineExceeded
		}
		return writeOut(path, flush)
	}
}

func (f Files) fileFlush() func(*os.File) error {
	if f.flush != nil {
		return f.flush
	}
	return func(file *os.File) error { return unix.Fsync(int(file.Fd())) }
}

// durable writes the staged tree to the disk. The files were copied moments
// ago; a power loss after an unflushed rename can leave the slot holding an app
// of empty files that no later start accepts. After WriteAhead there is little
// left to write.
func (p *placement) durable(until time.Time) error {
	flush := writeBefore(until, p.flush)
	if err := writeTree(p.stage.Name(), flush); err != nil {
		return err
	}
	// The evidence directory names the staged bundle. Its full sync comes last:
	// on macOS it is the one that empties the drive's cache for all of them.
	if err := flush(p.parent.Name()); err != nil {
		return err
	}
	return p.parent.Sync()
}

// Prepare flushes the staged tree and prepares the one rename of staged.app
// from the held evidence into Farol.app in the held applications directory. A
// fence refusal becomes a certain move Failure with the refusal's code.
func (p *placement) Prepare(parent, stage, applications installdomain.Identity, until time.Time, fence func(context.Context) error) (client.InstallMove, error) {
	if err := p.durable(until); err != nil {
		return nil, err
	}
	left := movenative.Location{Parent: movenative.Directory{File: p.parent, Identity: movenative.Identity(parent), Kind: movenative.OwnedParent}, Name: "staged.app"}
	right := movenative.Location{Parent: movenative.Directory{File: p.applications, Identity: movenative.Identity(applications), Kind: movenative.SharedApplicationsParent}, Name: "Farol.app"}
	operation, err := movenative.PrepareRename(left, right, movenative.Identity(stage), until, certain(fence))
	if err != nil {
		return nil, err
	}
	return move{operation: operation}, nil
}

// certain turns every fence refusal into a certain Failure: each precedes the
// namespace operation. The move may still promote pin-cleanup uncertainty.
func certain(fence func(context.Context) error) movenative.Fence {
	return func(ctx context.Context) error {
		if e := fence(ctx); e != nil {
			return &movenative.Failure{Code: e.Error()}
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
	v, err := tree.New(p.applications, app, "Farol.app", tree.Expected{TreeSHA256: m.ArtifactSha256, Version: m.Version, BuildID: m.BuildID}, identitynative.Verify)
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
type move struct{ operation *movenative.Operation }

// Run makes the move and returns its error unchanged with its outcome facts.
func (m move) Run(ctx context.Context) (installdomain.MoveOutcome, error) {
	err := m.operation.Run(ctx)
	return outcome(err), err
}

// outcome reads a move error's facts. move returns bare context
// cancellation only before dispatch; cancellation after a native attempt is
// wrapped in an uncertain Failure.
func outcome(err error) installdomain.MoveOutcome {
	if err == nil {
		return installdomain.MoveOutcome{}
	}
	result := installdomain.MoveOutcome{Canceled: errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)}
	var failure *movenative.Failure
	if errors.As(err, &failure) {
		result.Failure, result.Uncertain = true, failure.Uncertain
	}
	return result
}
