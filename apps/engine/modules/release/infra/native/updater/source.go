//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"runtime"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/profile"
)

// LocalPackage is supplied by the trusted launcher after content attestation.
// These are borrowed directories, not wire fields. The launcher retains them
// and owns the private copy and recovery parent even on an uncertain return.
type LocalPackage struct {
	Home, Location                 string
	Binding                        profile.Binding
	Application, Private, Recovery *os.File
	Artifact, MetadataSHA256       string
	RecoveryID                     string
	Approved                       selection.Running
}

func (p LocalPackage) paths(ctx context.Context, archive string) (string, error) {
	root := p.Home + "/Library/Application Support/io.github.legrch.farol"
	if !profile.ValidBinding(p.Binding) || p.Binding.Root != root+"/farol-state/go-core" || p.Home == "" {
		return "", fail(false)
	}
	var slot string
	switch p.Location {
	case "shared":
		slot = "/Applications/Farol.app"
	case "legacy":
		slot = p.Home + "/Applications/Farol.app"
	default:
		return "", fail(false)
	}
	return slot, checkLocalPaths(ctx, root, slot, archive, p.Artifact, p.Application, p.Private, p.Recovery)
}

// WithPackage is for the already-routed local command only. The profile's
// lifetime claim is nonblocking. Nothing can switch this operation to another
// owner. A helper still running after a lost response keeps its original image
// until local has joined it and released the complete ownership scope.
func (i *Initiator) WithPackage(ctx context.Context, p LocalPackage, source release.Build, archive string, manifest []byte,
	check func(context.Context, string, download.Archive) error, run func(context.Context, *verification.Target, *Backup) error) (result error) {
	if i == nil || i.state == nil || !i.state.spent.CompareAndSwap(false, true) {
		return fail(true)
	}
	if ctx == nil || runtime.GOOS != "darwin" || run == nil || check == nil || int64(len(manifest)) > selection.SourceAsset.Ceiling() {
		return fail(false)
	}
	until, ok := ctx.Deadline()
	if !ok || bound(ctx, until, time.Now) != nil {
		return fail(false)
	}
	raw := append([]byte(nil), manifest...)
	m, ok := selection.ReadSupervised(raw, p.Approved, signature.Pinned())
	if !ok || m.TeamID != "" || len(p.MetadataSHA256) != 64 || source.Version == "" || len(source.BuildID) != 64 || len(source.Digest) != 64 {
		return fail(false)
	}
	slot, err := p.paths(ctx, archive)
	if err != nil {
		return err
	}
	if err = check(ctx, archive, download.Archive{Size: m.ArchiveSize, SHA256: m.ArchiveSha256}); err != nil {
		return err
	}
	if err = bound(ctx, until, time.Now); err != nil {
		return err
	}
	var target *verification.Target
	defer func() {
		if target != nil {
			result = join(true, result, target.Close(), bound(ctx, until, time.Now))
		}
	}()
	return i.state.local(ctx, p.Home, p.Location, p.Binding, func(active context.Context, o *LocalOwners) error {
		// The lifetime claim, drain and both slot and promotion leases precede
		// the first observation used for installation.
		if o.local.slotPath != slot {
			return fail(false)
		}
		running, err := o.Source(active, source)
		if err != nil || running.Channel != m.Channel || !running.Installed.Precedes(m) {
			return fail(false, err)
		}
		first, err := o.ObserveOffline(active, release.HelperSelfIdentity{})
		if err != nil || !first.Confirms(first) {
			return fail(false, err)
		}
		// The same handoff.Offline retains this exact pair for the remaining observations.
		if _, err = p.paths(active, archive); err != nil {
			return err
		}
		target, err = verification.CaptureTarget(active, verification.TargetInput{Application: p.Application, Private: p.Private, Installed: slot, Artifact: p.Artifact, MetadataSHA256: p.MetadataSHA256, Approved: p.Approved, Manifest: raw})
		if err != nil || target == nil {
			return fail(true, err)
		}
		if _, err = p.paths(active, archive); err != nil {
			return fail(true, err)
		}
		if last, err := o.ObserveOffline(active, release.HelperSelfIdentity{}); err != nil || !last.Confirms(first) {
			return fail(true, err)
		}
		return o.WithPreservation(active, p.Recovery, p.RecoveryID, func(backup *Backup) error {
			if err := run(active, target, backup); err != nil {
				return err
			}
			if !o.local.transferred || o.local.process == nil || !target.Retains(active) {
				return fail(true)
			}
			return o.CheckProfile(active)
		})
	})
}
