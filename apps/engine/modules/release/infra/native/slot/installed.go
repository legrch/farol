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
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/identity"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
)

// Installed measures the application that a slot holds.
type Installed struct{}

var _ client.DeliverySlot = Installed{}

// Holds is whether the whole content at that path is the build's, and the content
// says so of itself. Another content is an answer; one that cannot be read, or
// that changes meanwhile, is none.
func (Installed) Holds(ctx context.Context, slot string, build release.Build) (held bool, failure error) {
	if !filepath.IsAbs(slot) || filepath.Clean(slot) != slot {
		return false, unix.EINVAL
	}
	parent, err := os.OpenFile(filepath.Dir(slot), directoryFlags(), 0)
	if err != nil {
		return false, err
	}
	// It was only read.
	defer func() { _ = parent.Close() }()
	fd, err := unix.Openat(int(parent.Fd()), filepath.Base(slot), directoryFlags(), 0)
	if err != nil {
		return false, err
	}
	app := os.NewFile(uintptr(fd), "installed-app")
	defer func() { _ = app.Close() }()
	verifier, err := tree.New(parent, app, filepath.Base(slot), tree.Expected{TreeSHA256: build.Digest, Version: build.Version, BuildID: build.BuildID}, identity.Verify)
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
