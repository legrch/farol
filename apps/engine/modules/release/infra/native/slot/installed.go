//go:build darwin || linux

package slot

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/identity"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
)

// Installed measures the application that a slot holds.
type Installed struct{}

var _ client.DeliverySlot = Installed{}

// Holds is whether the whole content at that path is the build's, and the content
// says so of itself. Another content is an answer; one that cannot be read, or
// that changes meanwhile, is none.
func (Installed) Holds(ctx context.Context, slot string, build release.Build) (bool, error) {
	if !filepath.IsAbs(slot) || filepath.Clean(slot) != slot {
		return false, unix.EINVAL
	}
	parent, err := os.OpenFile(filepath.Dir(slot), directoryFlags(), 0)
	if err != nil {
		return false, err
	}
	// It was only read.
	defer func() { _ = parent.Close() }()
	return inspect(ctx, parent, filepath.Base(slot), build, identity.Verify)
}

// Source measures the approved installation as data. Identity is read from
// the same inventory as the artifact, never by reopening the slot afterwards.
func (Installed) Source(ctx context.Context, applications *os.File, approved release.Build) (selection.Running, error) {
	var running selection.Running
	held, err := inspect(ctx, applications, "Farol.app", approved, func(ctx context.Context, plist, build []byte, version, id string) error {
		var failure error
		running, failure = identity.VerifySource(ctx, plist, build, version, id, approved.Digest)
		return failure
	})
	if err != nil {
		return selection.Running{}, err
	}
	if !held {
		return selection.Running{}, &tree.Error{Code: tree.CodeDigest}
	}
	return running, nil
}

func inspect(ctx context.Context, parent *os.File, leaf string, build release.Build, verify tree.IdentityVerifier) (bool, error) {
	if parent == nil {
		return false, unix.EINVAL
	}
	fd, err := unix.Openat(int(parent.Fd()), leaf, directoryFlags(), 0)
	if err != nil {
		return false, err
	}
	app := os.NewFile(uintptr(fd), "installed-app")
	defer func() { _ = app.Close() }()
	verifier, err := tree.New(parent, app, leaf, tree.Expected{TreeSHA256: build.Digest, Version: build.Version, BuildID: build.BuildID}, verify)
	if err != nil {
		return false, err
	}
	_, err = verifier.Verify(ctx)
	var refused *tree.Error
	if errors.As(err, &refused) && refused.Code == tree.CodeDigest {
		return false, nil
	}
	return err == nil, err
}
