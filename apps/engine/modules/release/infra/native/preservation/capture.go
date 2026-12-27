//go:build darwin || linux

package preservation

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	"github.com/legrch/farol/pkg/descriptor"
)

const (
	appName     = "Farol.app"
	profileName = "profile"
	receiptName = "preservation.json"
)

// Request is assembled under the existing lifetime, promotion, installation
// and Computer exclusions. None of these handles comes from a wire request.
// The caller retains them and the approved Source through the last Verify.
type Request struct {
	Applications, Application, Profile, Parent, Mutation *os.File
	Source                                               release.Build
	Proof                                                updater.Closure
	Observe                                              func(context.Context) (updater.Closure, error)
}

// Partial identifies evidence to preserve, never a successful capture.
type Partial struct {
	Root  string
	cause error
}

func (p *Partial) Error() string { return "closed update preservation incomplete" }
func (p *Partial) Unwrap() error { return p.cause }

type roots map[string]unix.Stat_t

func sameDirectory(a, b unix.Stat_t) bool {
	return descriptor.Same(a, b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Mode&unix.S_IFMT == unix.S_IFDIR
}

// Only the already admitted installation parent may use the shared
// Applications exception. It never applies to a profile or backup parent.
func permittedParent(path, dir string, app bool, held, named unix.Stat_t) bool {
	if app && path == "/Applications/Farol.app" && dir == "/Applications" {
		return route.SameSharedApplications(held, named)
	}
	return named.Mode&unix.S_IFMT == unix.S_IFDIR &&
		(int(named.Uid) == os.Geteuid() || dir != path && named.Uid == 0) &&
		(named.Mode&0022 == 0 || dir != path && named.Uid == 0 && named.Mode&unix.S_ISVTX != 0)
}

func (p roots) application(r Request) bool {
	held, err := descriptor.Stat(int(r.Applications.Fd()))
	if err != nil || !sameDirectory(held, p[filepath.Dir(r.Application.Name())]) {
		return false
	}
	st, ok := descriptor.Named(int(r.Applications.Fd()), appName, int(r.Application.Fd()))
	return ok && sameDirectory(st, p[r.Application.Name()])
}

// CheckParent is what a capture asks of the folder that gets the saved pair, and
// of every folder above it. It only reads, so it can be asked before anything else.
func CheckParent(parent *os.File) error {
	if parent == nil {
		return errInventory
	}
	return make(roots).pin(parent, false, unix.Stat_t{})
}

// pin remembers the folder f and all above it. Only the application has the
// shared parent apps, and only it need not be private.
func (p roots) pin(f *os.File, application bool, apps unix.Stat_t) error {
	path := f.Name()
	if !filepath.IsAbs(path) || path == "/" || filepath.Clean(path) != path || len(path) > inventoryPathBytes {
		return errInventory
	}
	for dir := path; ; dir = filepath.Dir(dir) {
		var st unix.Stat_t
		if unix.Lstat(dir, &st) != nil || !permittedParent(path, dir, application, apps, st) {
			return errInventory
		}
		if previous, ok := p[dir]; ok && !sameDirectory(st, previous) {
			return errInventory
		}
		p[dir] = st
		if dir == "/" {
			break
		}
	}
	held, err := descriptor.Stat(int(f.Fd()))
	if err != nil || !sameDirectory(held, p[path]) || !application && held.Mode&07777 != 0700 {
		return errInventory
	}
	return nil
}

// Remember path identities, not timestamps of shared ancestors. A sticky
// temporary ancestor is allowed above a private directory only.
func pinRoots(r Request) (roots, error) {
	pins := make(roots)
	if r.Applications == nil || r.Application == nil || r.Profile == nil || r.Parent == nil || r.Mutation == nil || r.Observe == nil ||
		filepath.Base(r.Application.Name()) != appName || filepath.Base(r.Profile.Name()) != "io.github.legrch.farol" {
		return nil, errInventory
	}
	apps, err := descriptor.Stat(int(r.Applications.Fd()))
	if err != nil {
		return nil, errInventory
	}
	for _, f := range []*os.File{r.Application, r.Profile, r.Parent} {
		if err := pins.pin(f, f == r.Application, apps); err != nil {
			return nil, err
		}
	}
	if !pins.application(r) {
		return nil, errInventory
	}
	// Compare physical ancestors, including on case-insensitive volumes.
	for _, f := range []*os.File{r.Parent, r.Profile, r.Application} {
		for path := f.Name(); ; path = filepath.Dir(path) {
			for _, src := range []*os.File{r.Profile, r.Application} {
				if f != src && descriptor.Same(pins[path], pins[src.Name()]) {
					return nil, errInventory
				}
			}
			if path == "/" {
				break
			}
		}
	}
	state := filepath.Join(r.Profile.Name(), "farol-state")
	var st unix.Stat_t
	id := r.Proof.Receipt.StateIdentity
	if unix.Lstat(state, &st) != nil || !capacityParent(st, st) ||
		strconv.FormatUint(uint64(st.Dev), 10) != id.Device || strconv.FormatUint(st.Ino, 10) != id.Inode {
		return nil, errInventory
	}
	pins[state] = st
	// A borrowed descriptor for another empty folder cannot authorize
	// excluding it from the saved profile.
	marker := filepath.Join(state, "secure-mcp-connector", "computer-authority", "execution-fence-mutation.lock")
	if r.Mutation.Name() != marker {
		return nil, errInventory
	}
	info, err := descriptor.Stat(int(r.Mutation.Fd()))
	if err != nil || !capacityParent(info, info) {
		return nil, errInventory
	}
	pins[marker] = info
	return pins, nil
}

func (p roots) check(ctx context.Context, r Request) error {
	return p.checkMode(ctx, r, false)
}

func (p roots) checkMode(ctx context.Context, r Request, savedOnly bool) error {
	if ctx == nil || ctx.Err() != nil {
		return errInventory
	}
	for name, initial := range p {
		if savedOnly && name == r.Application.Name() {
			continue
		}
		var current unix.Stat_t
		if unix.Lstat(name, &current) != nil || !sameDirectory(initial, current) {
			return errInventory
		}
	}
	apps, err := descriptor.Stat(int(r.Applications.Fd()))
	if err != nil || !sameDirectory(apps, p[filepath.Dir(r.Application.Name())]) {
		return errInventory
	}
	if !savedOnly && !p.application(r) {
		return errInventory
	}
	var mutation unix.Stat_t
	if unix.Lstat(r.Mutation.Name(), &mutation) != nil || !stableInventory(mutation, p[r.Mutation.Name()]) {
		return errInventory
	}
	for _, f := range []*os.File{r.Application, r.Profile, r.Parent, r.Mutation} {
		if savedOnly && f == r.Application {
			continue
		}
		held, err := descriptor.Stat(int(f.Fd()))
		if err != nil || !sameDirectory(held, p[f.Name()]) {
			return errInventory
		}
	}
	return ctx.Err()
}

func (p roots) observe(ctx context.Context, r Request) error {
	return p.observeMode(ctx, r, false)
}

func (p roots) observeMode(ctx context.Context, r Request, savedOnly bool) error {
	if err := p.checkMode(ctx, r, savedOnly); err != nil {
		return err
	}
	closure, err := r.Observe(ctx)
	if err != nil || !closure.Confirms(r.Proof) {
		return errors.Join(errInventory, err)
	}
	return p.checkMode(ctx, r, savedOnly)
}

// Capture creates an independently measured application/profile pair. The
// record is written last. Its presence alone never qualifies a partial tree.
func Capture(ctx context.Context, r Request) (*Pair, error) {
	return capture(ctx, r, "")
}

// CaptureFor uses a fresh recovery ID chosen by the trusted caller before
// launch, independently of the update operation ID. A collision stops capture.
func CaptureFor(ctx context.Context, r Request, recoveryID string) (*Pair, error) {
	if !updater.ID(recoveryID) {
		return nil, errInventory
	}
	return capture(ctx, r, recoveryID)
}

func capture(ctx context.Context, r Request, recoveryID string) (pair *Pair, err error) {
	if ctx == nil || ctx.Err() != nil || r.Proof.Desktop.PID == int64(os.Getpid()) {
		return nil, errInventory
	}
	if _, err = receipt(r.Source, r.Proof, r.Source.Digest); err != nil {
		return nil, err
	}
	pins, err := pinRoots(r)
	if err != nil {
		return nil, err
	}
	if err = pins.observe(ctx, r); err != nil {
		return nil, err
	}
	var limits budget
	app := sourceTree{root: r.Application, path: r.Application.Name()}
	profile := sourceTree{root: r.Profile, path: r.Profile.Name(), mutation: r.Mutation}
	if app.entries, err = inventory(ctx, app.root, app.path, &limits); err != nil {
		return nil, err
	}
	if profile.entries, err = inventory(ctx, profile.root, profile.path, &limits); err != nil {
		return nil, err
	}
	if _, err = profile.transient(); err != nil {
		return nil, err
	}
	if err = preflightSpace(r.Parent, pins[r.Parent.Name()], limits); err != nil {
		return nil, err
	}
	if err = (tree.Measurer{}).Measure(ctx, app.path, r.Source.Digest); err != nil {
		return nil, err
	}
	if err = pins.observe(ctx, r); err != nil {
		return nil, err
	}
	const prefix = updater.PairPrefix
	name := prefix + recoveryID
	if recoveryID == "" {
		name, err = descriptor.Name(prefix, 16, "")
		if err != nil {
			return nil, err
		}
	}
	root := filepath.Join(r.Parent.Name(), name)
	if len(root) > inventoryPathBytes {
		return nil, errInventory
	}
	check := func() error { return pins.check(ctx, r) }
	fd := int(r.Parent.Fd())
	// Report the wrapper on every failure after exclusive creation,
	// including a failed first open.
	if err = check(); err != nil {
		return nil, err
	}
	if err = unix.Mkdirat(fd, name, 0700); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			pair = nil
			err = &Partial{Root: root, cause: err}
		}
	}()
	wrapper, err := openDirectory(r.Parent, name, root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, wrapper.Close()) }()
	initial, err := descriptor.Stat(int(wrapper.Fd()))
	if err != nil || !capacityParent(initial, initial) {
		return nil, errInventory
	}
	guard := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, ok := descriptor.Named(fd, name, int(wrapper.Fd()))
		if !ok || !capacityParent(current, initial) {
			return errInventory
		}
		var named unix.Stat_t
		if unix.Lstat(root, &named) != nil || !capacityParent(named, initial) {
			return errInventory
		}
		return nil
	}
	s := &savedPair{request: r, pins: pins, root: root}
	for _, part := range []struct {
		name string
		src  sourceTree
		dest *savedTree
	}{
		{appName, app, &s.app}, {profileName, profile, &s.profile},
	} {
		if err = pins.observe(ctx, r); err != nil {
			return nil, err
		}
		out := destination{ctx: ctx, parent: wrapper, name: part.name, guard: guard}
		digest, e := part.src.transfer(ctx, &out)
		if e != nil {
			return nil, e
		}
		*part.dest = savedTree{name: part.name, entries: out.saved, digest: digest}
		if part.name == profileName {
			s.settings = out.settings
		}
	}
	if err = pins.observe(ctx, r); err != nil {
		return nil, err
	}
	raw, err := receipt(r.Source, r.Proof, s.profile.digest)
	if err != nil {
		return nil, err
	}
	item := entry{stat: unix.Stat_t{Mode: unix.S_IFREG | 0400, Nlink: 1, Size: int64(len(raw))}}
	s.record, s.sum, err = writeFile(ctx, int(wrapper.Fd()), receiptName, item, guard, func(w io.Writer) ([32]byte, error) {
		_, e := w.Write(raw)
		return sha256.Sum256(raw), e
	})
	if err != nil {
		return nil, err
	}
	if err = errors.Join(wrapper.Sync(), r.Parent.Sync(), guard()); err != nil {
		return nil, err
	}
	if s.identity, err = descriptor.Stat(int(wrapper.Fd())); err != nil {
		return nil, err
	}
	if err = s.verify(ctx, []sourceTree{app, profile}, false); err != nil {
		return nil, err
	}
	return &Pair{state: s}, nil
}

func openDirectory(parent *os.File, name, path string) (*os.File, error) {
	if !validWriteName(name) {
		return nil, errInventory
	}
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errInventory
	}
	return os.NewFile(uintptr(fd), path), nil
}
