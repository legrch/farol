// Package image is the owner of the private copy of the installed image from
// which an updated app runs its executables. The copy is made and authenticated
// by the desktop's update; this package makes none and repairs none. Before each
// use it looks again: the copy is still held in private directories of this
// user, and its whole tree still has the digest that was authenticated, which
// Release reads.
//
// The first copy that passes is the only one of this process: another path,
// digest or physical directory or executable is refused from then on. No digest
// is remembered, so every Recheck reads the whole tree again.
package image

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	imagect "github.com/legrch/farol/apps/engine/modules/release/inbound/peers/image"
)

// ErrUnconfirmed refuses a copy that was not shown to be the authenticated one.
var ErrUnconfirmed = failure.New(failure.Refused, "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED")

// verifier is Release's published verification of an image.
type verifier interface {
	Verify(context.Context, imagect.VerifyRequest) (*imagect.VerifyResponse, error)
}

// Copy rechecks the private copy this process runs from.
type Copy struct {
	release verifier
	mu      sync.Mutex
	held    *held
}

var _ capability.InstalledImage = (*Copy)(nil)

// New composes the owner over Release's verification; without it every copy is
// refused.
func New(release *imagect.Contract) *Copy {
	if release == nil {
		return &Copy{}
	}
	return &Copy{release: release}
}

// The layout the desktop's capture publishes:
// <private>/installed-execution/<digest>/Farol.app, whose code is under
// Contents/Resources/app.
const (
	captures = "installed-execution"
	bundle   = "Farol.app"
	code     = string(filepath.Separator) + "Contents" + string(filepath.Separator) + "Resources" + string(filepath.Separator) + "app"
)

// place is where a told image lies: its app, refused unless the paths are
// clean, the layout is the capture's under this digest and the executable is a
// file of the app.
func place(told capability.Image) (string, bool) {
	app, found := strings.CutSuffix(told.Directory, code)
	clean := func(path string) bool { return filepath.IsAbs(path) && filepath.Clean(path) == path }
	ok := found && digest.Valid(told.Digest) && clean(told.Directory) && clean(told.Executable) &&
		filepath.Base(app) == bundle && filepath.Base(filepath.Dir(app)) == told.Digest &&
		filepath.Base(filepath.Dir(filepath.Dir(app))) == captures &&
		strings.HasPrefix(told.Executable, app+string(filepath.Separator))
	return app, ok
}

// contains reports that program is a file below directory, which observe requires
// to be reached through no link. Program may have been started through one.
func contains(directory, program string) bool {
	real, err := filepath.EvalSymlinks(program)
	return err == nil && filepath.IsAbs(real) && strings.HasPrefix(real, directory+string(filepath.Separator))
}

// Recheck refuses a copy that is not the authenticated one. It looks at the
// directories before the tree is read and again after it.
func (c *Copy) Recheck(ctx context.Context, told capability.Image) error {
	app, ok := place(told)
	ok = ok && contains(told.Directory, told.Program)
	if c == nil || c.release == nil || ctx == nil || ctx.Err() != nil || !ok {
		return ErrUnconfirmed
	}
	before, ok := observe(app, told)
	if !ok || !c.same(before) {
		return ErrUnconfirmed
	}
	if _, err := c.release.Verify(ctx, imagect.VerifyRequest{Path: app, TreeSHA256: told.Digest}); err != nil {
		return ErrUnconfirmed
	}
	after, ok := observe(app, told)
	if !ok || after != before || ctx.Err() != nil || !c.hold(after) {
		return ErrUnconfirmed
	}
	return nil
}

// same reports that seen does not differ from the copy that already passed.
func (c *Copy) same(seen held) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.held == nil || *c.held == seen
}

// hold keeps the first copy that passed, false where another one is held.
func (c *Copy) hold(seen held) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held == nil {
		c.held = &seen
	}
	return *c.held == seen
}
