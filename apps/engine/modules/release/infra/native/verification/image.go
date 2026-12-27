//go:build unix

package verification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"

	"errors"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
	"github.com/legrch/farol/pkg/trace"
)

// Image is the source of the tools: the image that the desktop captured of the
// running application, or the tools of an installation that has none. The desktop
// says which one it is; that it still is what was captured is measured here.
type Image struct {
	trees client.TreeMeasure
	pin   signature.Pin
	mu    sync.Mutex
	image delivery.Image
}

var _ client.DeliveryImage = (*Image)(nil)

// NewImage measures with trees. Until Select it has no tools. pin is the publisher
// of this build.
func NewImage(trees client.TreeMeasure, pin signature.Pin) *Image {
	return &Image{trees: trees, pin: pin}
}

// Select names the image of the next package.
func (i *Image) Select(image delivery.Image) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.image = image
}

// Tools admits the tools for one package.
func (i *Image) Tools(context.Context) (Tools, error) {
	i.mu.Lock()
	image := i.image
	i.mu.Unlock()
	for _, path := range []string{image.Extractor, image.Verifier, image.Node} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || image.App != "" && !strings.HasPrefix(path, image.App+"/") {
			return Tools{}, errFile
		}
	}
	tools := Tools{Extractor: image.Extractor, Verifier: image.Verifier, Node: image.Node}
	if image.App == "" {
		if i.pin.Set() {
			// Nothing says what the extractor of this installation has to be.
			return Tools{}, errFile
		}
		return tools, nil
	}
	if i.pin.Set() {
		tools.Pin = func() (string, error) { return extractorOf(image) }
	}
	tools.Recheck = func(ctx context.Context) error {
		// Nobody else can reach the image, and it is still the measured one.
		above, err := stage.Private(filepath.Dir(image.App))
		if err != nil {
			return err
		}
		if err := above.Close(); err != nil {
			return err
		}
		return i.trees.Measure(ctx, image.App, image.Digest)
	}
	return tools, nil
}

// extractorOf is what the build manifest of the captured application says of its
// extractor. The whole image is measured before it is asked, and the package that
// is judged has no part in it.
func extractorOf(image delivery.Image) (digest string, err error) {
	inside := strings.TrimPrefix(verification.Manifest, verification.App+"/")
	if filepath.Dir(image.Extractor) != filepath.Join(image.App, filepath.Dir(inside)) {
		return "", errFile
	}
	root, err := os.OpenRoot(image.App)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	data, err := document(root, inside, verification.MaxDocumentBytes)
	if err != nil {
		return "", err
	}
	digest, ok := verification.ExtractorDigest(data)
	if !ok {
		return "", errFile
	}
	return digest, nil
}

// HelperImage retains a separately admitted, private TARGET image. A package
// under verification, the installed source and an executable named by a caller
// are never alternative sources of authority. The caller keeps this image
// immutable and holds it through child exit.
type HelperImage struct{ state *helperState }

type helperState struct {
	gate           chan struct{}
	parent         *folder
	held           *os.File
	app            string
	target         release.Build
	observe        func(context.Context, *folder, release.Build) bool
	dirs           []os.FileInfo
	info           unix.Stat_t
	decl           verification.Binary
	metadata       string
	closed, failed bool
	closeErr       error
}

// Helper retains the engine of the image that is selected now, if the image is
// the private one of the build that runs. An installation without such an image,
// or an image of any other build, supplies no helper.
func (i *Image) Helper(ctx context.Context, running release.Build) (*HelperImage, error) {
	i.mu.Lock()
	image := i.image
	i.mu.Unlock()
	if image.App == "" || image.Digest == "" || image.Digest != running.Digest {
		return nil, errFile
	}
	root, err := os.OpenRoot(filepath.Dir(image.App))
	if err != nil {
		return nil, err
	}
	data, err := document(root, verification.Manifest, verification.MaxDocumentBytes)
	if err = errors.Join(err, root.Close()); err != nil {
		return nil, err
	}
	// The digest of the whole image vouches for this manifest once captureHelper
	// has measured it, and captureHelper reads the same manifest again.
	goos, goarch := enginePlatform()
	m, ok := verification.Describes(data, running, goos, goarch)
	if !ok {
		return nil, errFile
	}
	return captureHelper(ctx, image.App, m, func(ctx context.Context, _ *folder, build release.Build) bool {
		return build == running && i.trees.Measure(ctx, image.App, build.Digest) == nil
	})
}

const helperEntry = verification.Resources + "/farol-backend"

// captureHelper retains the verified engine of a separately admitted image.
// Each subsequent measurement sees the same held parent.
func captureHelper(ctx context.Context, app string, m selection.Manifest, observe func(context.Context, *folder, release.Build) bool) (result *HelperImage, err error) {
	if ctx == nil || ctx.Err() != nil || observe == nil || !filepath.IsAbs(app) || filepath.Clean(app) != app || filepath.Base(app) != verification.App || m.SourceDirty || m.Platform != "darwin" && !trace.On || m.BuildID == "" || m.Version == "" || m.ArtifactSha256 == "" {
		return nil, errFile
	}
	dir, err := openFolder(filepath.Dir(app), true)
	if err != nil {
		return nil, err
	}
	s := &helperState{gate: make(chan struct{}, 1), parent: dir, app: app, observe: observe, target: release.Build{Version: m.Version, BuildID: m.BuildID, Digest: m.ArtifactSha256}}
	h := &HelperImage{state: s}
	defer func() {
		if result == nil {
			err = errors.Join(err, h.Close())
		}
	}()
	if !s.directories(true) || !s.measure(ctx) {
		return nil, errFile
	}
	manifest, err := document(dir.root, verification.Manifest, verification.MaxDocumentBytes)
	if err != nil {
		return nil, err
	}
	digest, ok := verification.CoreDigest(manifest)
	if !ok {
		return nil, errFile
	}
	core, err := document(dir.root, verification.Core, verification.MaxCoreBytes)
	if err != nil || sum(core) != digest {
		return nil, errors.Join(err, errFile)
	}
	s.metadata = sum(manifest)
	s.decl, ok = verification.CoreExecutable(manifest, core, m)
	if !ok {
		return nil, errFile
	}
	s.held, err = dir.root.OpenFile(helperEntry, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err = unix.Fstat(int(s.held.Fd()), &s.info); err != nil {
		return nil, err
	}
	if s.info.Mode&unix.S_IFMT != unix.S_IFREG || int(s.info.Uid) != os.Getuid() || s.info.Mode&0o7022 != 0 || s.info.Mode&0o100 == 0 || s.info.Nlink != 1 || s.info.Size != s.decl.Size || !s.verify(ctx) {
		return nil, errFile
	}
	return h, nil
}

func (s *helperState) directories(first bool) bool {
	if unchanged(s.parent) != nil {
		return false
	}
	if _, err := inspect(s.parent.path, true); err != nil {
		return false
	}
	var path string
	for i, part := range strings.Split(verification.Resources, "/") {
		path = filepath.Join(path, part)
		info, err := s.parent.root.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return false
		}
		if first {
			s.dirs = append(s.dirs, info)
		} else if !os.SameFile(info, s.dirs[i]) {
			return false
		}
	}
	return true
}

func (s *helperState) measure(ctx context.Context) bool {
	if ctx.Err() != nil || !s.directories(false) {
		return false
	}
	return s.observe(ctx, s.parent, s.target) && ctx.Err() == nil && s.directories(false)
}

func (s *helperState) sameFile() bool {
	var now unix.Stat_t
	if !s.directories(false) || unix.Fstat(int(s.held.Fd()), &now) != nil || !untouched(s.info, now) {
		return false
	}
	named, err := s.parent.root.Lstat(helperEntry)
	if err != nil || !named.Mode().IsRegular() {
		return false
	}
	held, err := s.held.Stat()
	return err == nil && os.SameFile(named, held)
}

func (s *helperState) verify(ctx context.Context) bool {
	if !s.measure(ctx) || !s.sameFile() {
		return false
	}
	build, err := document(s.parent.root, verification.Manifest, verification.MaxDocumentBytes)
	if err != nil || sum(build) != s.metadata {
		return false
	}
	core, err := document(s.parent.root, verification.Core, verification.MaxCoreBytes)
	hash, ok := verification.CoreDigest(build)
	if err != nil || !ok || sum(core) != hash {
		return false
	}
	// Hash the pinned file in bounded chunks, without buffering a backend
	// or advancing an offset shared with another observation.
	digest := sha256.New()
	reader := io.NewSectionReader(s.held, 0, s.decl.Size)
	var buf [65536]byte
	for n := int64(0); n < s.decl.Size; {
		if ctx.Err() != nil {
			return false
		}
		read, err := reader.Read(buf[:])
		if err != nil || read == 0 {
			return false
		}
		digest.Write(buf[:read])
		n += int64(read)
	}
	return hex.EncodeToString(digest.Sum(nil)) == s.decl.Digest && s.sameFile() && ctx.Err() == nil
}

// WithExecutable brackets the trusted synchronous action with fresh checks.
// A changed image stays refused even if its old names reappear. This does not
// assert that a pathname-based exec is atomic against an outside writer.
func (h *HelperImage) WithExecutable(ctx context.Context, target release.Build, fn func(string) error) (err error) {
	if h == nil || h.state == nil || ctx == nil || fn == nil {
		return errFile
	}
	s := h.state
	select {
	case s.gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.gate }()
	if s.closed || s.failed {
		return errChanged
	}
	s.failed = true
	if target != s.target || !s.verify(ctx) {
		return errChanged
	}
	if err = fn(filepath.Join(s.parent.path, helperEntry)); err != nil {
		return err
	}
	if !s.sameFile() || ctx.Err() != nil {
		return errChanged
	}
	s.failed = false
	return nil
}

func (h *HelperImage) Close() error {
	if h == nil || h.state == nil {
		return errFile
	}
	s := h.state
	s.gate <- struct{}{}
	defer func() { <-s.gate }()
	if !s.closed {
		s.closed = true
		if s.held != nil {
			s.closeErr = s.held.Close()
		}
		s.closeErr = errors.Join(s.closeErr, s.parent.file.Close(), s.parent.root.Close())
	}
	return s.closeErr
}
