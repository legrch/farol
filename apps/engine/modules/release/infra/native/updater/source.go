//go:build darwin || linux

package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/preservation"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/profile"
)

// sharedSlot is the other place of an installation, beside the one in the home.
const sharedSlot = "/Applications/Farol.app"

func slotOf(home, location string) string {
	if location == "shared" {
		return sharedSlot
	}
	return home + "/Applications/Farol.app"
}

// locate finds the only installation of this home. Two of them are not chosen
// between.
func locate(home, shared string) (location string, err error) {
	present := func(path string) bool {
		_, err := os.Lstat(path)
		return !errors.Is(err, os.ErrNotExist)
	}
	switch everyone, own := present(shared), present(slotOf(home, "legacy")); {
	case everyone && own:
		return "", coded(delivery.SlotAmbiguous)
	case everyone:
		return "shared", nil
	case own:
		return "legacy", nil
	}
	return "", coded(delivery.SourceChanged)
}

// LocalPackage is what one command was given, and the home that it acts for. The
// owner opens every file of it by itself.
type LocalPackage struct {
	Home, RecoveryID string
	updater.Installation
}

// selected holds the package from before the first check to the last one.
type selected struct {
	LocalPackage
	support, slot, shared string
	location              string
	manifest              selection.Manifest
	app, private, retired *os.File
	target                *verification.Target
	check                 func(context.Context, string, download.Archive) error
	room                  func(ctx context.Context, application, profile string, parent *os.File) error
}

// open pins the two directories of the caller and makes the private one.
func (p *selected) open() error {
	hold := func(path string) (*os.File, error) {
		if real, err := filepath.EvalSymlinks(path); err != nil || real != path || !profile.ValidPath(path) {
			return nil, fail(false, err)
		}
		fd, err := unix.Open(path, profile.OpenFlags, 0)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	var err error
	if p.retired, err = hold(p.RecoveryParent); err != nil {
		return coded(delivery.RecoveryParentUnsafe, err)
	}
	if err := preservation.CheckParent(p.retired); err != nil {
		return coded(delivery.RecoveryParentUnsafe, err)
	}
	if p.app, err = hold(p.AppPath); err != nil {
		return coded(delivery.ResourcesInvalid, err)
	}
	temporary, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return coded(delivery.ResourcesInvalid, err)
	}
	private, err := os.MkdirTemp(temporary, "farol-closed-update-")
	if err != nil {
		return roomless(delivery.ResourcesInvalid, err)
	}
	if p.private, err = hold(private); err != nil {
		return coded(delivery.ResourcesInvalid, err, os.Remove(private))
	}
	return nil
}

// roomless is NoRoom for a full disk, and otherwise the given word.
func roomless(code delivery.Code, err error) error {
	if full(err) {
		code = delivery.NoRoom
	}
	return coded(code, err)
}

func full(err error) bool { return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) }

// alone refuses once another installation stands beside the selected one, or in
// its stead.
func (p *selected) alone() error {
	location, err := locate(p.Home, p.shared)
	if err != nil {
		return err
	}
	if location != p.location {
		return coded(delivery.SourceChanged)
	}
	return nil
}

// again looks at everything that was selected as if for the first time. The
// target also compares the artifact file with what it was.
func (p *selected) again(ctx context.Context) error {
	if err := p.alone(); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Lstat(p.ArchivePath, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != os.Geteuid() || st.Mode&0022 != 0 {
		return coded(delivery.ArchiveUnsafe, err)
	}
	if err := checkLocalPaths(ctx, p.support, p.slot, p.ArchivePath, p.ArtifactFile, p.app, p.private, p.retired); err != nil {
		return errors.Join(err, delivery.Refuse(delivery.ResourcesInvalid))
	}
	if err := preservation.CheckParent(p.retired); err != nil {
		return coded(delivery.RecoveryParentUnsafe, err)
	}
	// Farol must not be closed for a backup that has no room.
	if err := p.room(ctx, p.slot, p.support, p.retired); err != nil {
		return roomless(delivery.ResourcesInvalid, err)
	}
	if err := p.check(ctx, p.ArchivePath, download.Archive{Size: p.manifest.ArchiveSize, SHA256: p.manifest.ArchiveSha256}); err != nil {
		return coded(delivery.ArchiveChanged, err)
	}
	if p.target != nil && !p.target.Retains(ctx) {
		return coded(delivery.ResourcesChanged)
	}
	return nil
}

// lend gives the package to use and takes it back. The private copy is kept
// unless use has returned and its outcome is known: a panic is no outcome.
func (p *selected) lend(session *updater.ClosedCommand, use func() error) (result error) {
	keep := true
	defer func() { result = join(true, result, p.close(keep)) }()
	result = use()
	keep = result != nil && session.Unsettled()
	return result
}

// close gives the package up. The private copy goes with it unless the outcome is
// unknown: then a helper may still need it. A copy that cannot be removed is only
// a leftover in the temporary directory and changes no outcome.
func (p *selected) close(keep bool) error {
	var err error
	if p.target != nil {
		err = p.target.Close()
	}
	if p.private != nil && !keep {
		if held, e := p.private.Stat(); e == nil {
			if named, e := os.Lstat(p.private.Name()); e == nil && os.SameFile(held, named) {
				_ = os.RemoveAll(p.private.Name())
			}
		}
	}
	for _, file := range []*os.File{p.app, p.private, p.retired} {
		if file != nil {
			err = join(false, err, file.Close())
		}
	}
	return err
}

// WithPackage opens and copies what was selected, takes the promotion lease and
// lends the site to prepare. Under every claim it then lends the private copy and
// the backup to run. A helper still running after a lost response keeps its
// original image until local has joined it and released the complete scope.
func (i *Initiator) WithPackage(ctx context.Context, session *updater.ClosedCommand, p LocalPackage, check func(context.Context, string, download.Archive) error,
	prepare prepare, run func(context.Context, *verification.Target, *Backup) error) error {
	if i == nil || i.state == nil || !i.state.spent.CompareAndSwap(false, true) {
		return fail(true)
	}
	if ctx == nil || runtime.GOOS != "darwin" || run == nil || check == nil || session == nil || !profile.ValidPath(p.Home) || !updater.ID(p.RecoveryID) {
		return fail(false)
	}
	until, ok := ctx.Deadline()
	if !ok || bound(ctx, until, time.Now) != nil {
		return fail(false)
	}
	m, ok := selection.ReadSupervised(p.Manifest, p.Approved, signature.Pinned())
	if !ok || m.TeamID != "" {
		return coded(delivery.IdentitiesInvalid)
	}
	location, err := locate(p.Home, sharedSlot)
	if err != nil {
		return err
	}
	s := &selected{LocalPackage: p, support: p.Home + "/Library/Application Support/io.github.legrch.farol", location: location, slot: slotOf(p.Home, location), shared: sharedSlot, manifest: m, check: check, room: preservation.Room}
	return s.lend(session, func() error { return i.state.replace(ctx, session, s, prepare, run) })
}

// replace is the one replacement with the package s.
func (i *initiatorState) replace(ctx context.Context, session *updater.ClosedCommand, s *selected, prepare prepare, run func(context.Context, *verification.Target, *Backup) error) error {
	if err := s.open(); err != nil {
		return err
	}
	if err := s.again(ctx); err != nil {
		return err
	}
	var err error
	s.target, err = verification.CaptureTarget(ctx, verification.TargetInput{Application: s.app, Private: s.private, Installed: s.slot, Artifact: s.ArtifactFile, Approved: s.Approved, Manifest: s.LocalPackage.Manifest})
	if err != nil {
		return roomless(delivery.ResourcesInvalid, err)
	}
	m := s.manifest
	at := slotted{home: s.Home, location: s.location, source: s.Source, session: session, files: s.again, alone: s.alone, admits: func(running selection.Running) bool {
		return running.Channel == m.Channel && running.Installed.Precedes(m)
	}}
	return i.local(ctx, at, prepare, func(active context.Context, o *LocalOwners) error {
		return o.WithPreservation(active, s.retired, s.RecoveryID, func(backup *Backup) error {
			if err := run(active, s.target, backup); err != nil {
				return err
			}
			if !o.local.transferred || o.local.process == nil || !s.target.Retains(active) {
				return fail(true)
			}
			return o.CheckProfile(active)
		})
	})
}
