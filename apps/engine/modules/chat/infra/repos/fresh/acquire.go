//go:build darwin || linux

package fresh

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/opaque"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
)

var (
	errUnexplainedEntry = errors.New("unexplained entry")
	errInputInvalid     = errors.New("FRESH_SESSION_INPUT_INVALID")
	errClaimUnsafe      = errors.New("unsafe claim")
)

// scanBatch bounds the names held at once while the root is listed.
const scanBatch = 128

// list visits the names under a pinned directory a batch at a time. Every
// session that holds anything keeps its directory and history is append-only, so
// there is no total ceiling to apply to the root.
func list(ctx context.Context, root int, visit func(string) error) error {
	// A second open file leaves the held descriptor's read position alone.
	fd, err := unix.Openat(root, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	listing := os.NewFile(uintptr(fd), "fresh-session-root")
	defer listing.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := listing.Readdirnames(scanBatch)
		for _, name := range names {
			if err := visit(name); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Acquire claims root for one new session and creates its Chat root. Either
// every claim is held on return or none is. The caller holds generation to the
// wire "id" rule; the check here is only the floor of an opaque identifier.
func Acquire(ctx context.Context, original profile.Root, generation string) (*Repo, error) {
	if ctx == nil || ctx.Err() != nil || !opaque.Valid(generation) {
		return nil, errInputInvalid
	}
	s := &Repo{}
	fail := func() (*Repo, error) {
		return nil, errors.Join(errClaimUnconfirmed, s.Close())
	}
	// open opens leaf under the pinned directory at, so that nothing is reached
	// through the root's name once it is locked. keep holds it under the name
	// that Verify checks.
	open := func(at int, leaf string, create, directory bool) (*os.File, unix.Stat_t, error) {
		var st unix.Stat_t
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
		if create {
			flags = unix.O_RDWR | unix.O_CREAT | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
		}
		if directory {
			flags |= unix.O_DIRECTORY
		}
		fd, e := unix.Openat(at, leaf, flags, 0600)
		if e != nil {
			return nil, st, e
		}
		f := os.NewFile(uintptr(fd), "fresh-session-claim")
		mode := uint32(unix.S_IFREG | 0600)
		if directory {
			mode = unix.S_IFDIR | 0700
		}
		if unix.Fstat(fd, &st) != nil || uint32(st.Mode) != mode || st.Uid != original.OwnerUID || (!directory && st.Nlink != 1) {
			_ = f.Close()
			return nil, st, errClaimUnsafe
		}
		if !directory {
			if err := descriptor.Flock(ctx, fd, unix.LOCK_EX); err != nil {
				return nil, st, releaseClaim(f, err)
			}
		}
		return f, st, nil
	}
	keep := func(f *os.File, name string, st unix.Stat_t) {
		s.held = append(s.held, f)
		s.names = append(s.names, name)
		s.identities = append(s.identities, st)
	}
	hold := func(at int, leaf, name string, create, directory bool) error {
		f, st, e := open(at, leaf, create, directory)
		if e != nil {
			return e
		}
		keep(f, name, st)
		return nil
	}
	if filepath.Clean(original.Path) != original.Path {
		return fail()
	}
	canonical, e := filepath.EvalSymlinks(original.Path)
	if e != nil || canonical != original.Path {
		return fail()
	}
	if hold(unix.AT_FDCWD, original.Path, original.Path, false, true) != nil {
		return fail()
	}
	root, locked := s.identities[0], int(s.held[0].Fd())
	if uint64(root.Dev) != original.Device || uint64(root.Ino) != original.Inode {
		return fail()
	}
	// Before the first create: ordinary owners hold this directory shared (see
	// Share). The lock goes with the root's descriptor, which Close releases last.
	if descriptor.Flock(ctx, locked, unix.LOCK_EX) != nil {
		return fail()
	}
	claims := ownerClaims()
	examine := func(present int) error {
		// A partial legacy owner cannot be interpreted as an unused resource.
		if present != 0 && present != len(claims) {
			return errUnexplainedEntry
		}
		// A root no legacy owner used may hold only this claim and earlier
		// sessions.
		return list(ctx, locked, func(name string) error {
			if present == 0 && name != "fresh-session.claim" && !(len(name) == 70 && name[:6] == "fresh-") {
				return errUnexplainedEntry
			}
			return nil
		})
	}
	// A refusal must not create the session claim: in a root without legacy
	// claims it would refuse every ordinary owner from then on. A claim already
	// there is left to the checks below.
	var existing unix.Stat_t
	switch e := unix.Fstatat(locked, "fresh-session.claim", &existing, unix.AT_SYMLINK_NOFOLLOW); {
	case errors.Is(e, unix.ENOENT):
		present := 0
		for _, name := range claims {
			var claim unix.Stat_t
			e := unix.Fstatat(locked, name, &claim, unix.AT_SYMLINK_NOFOLLOW)
			if e == nil {
				present++
			} else if !errors.Is(e, unix.ENOENT) {
				return fail()
			}
		}
		if examine(present) != nil {
			return fail()
		}
	case e != nil:
		return fail()
	}
	if err := hold(locked, "fresh-session.claim", filepath.Join(original.Path, "fresh-session.claim"), true, false); err != nil {
		if descriptor.Held(err) || errors.Is(err, profile.CleanupUnknown) {
			if cleanup := s.Close(); cleanup != nil {
				return nil, errors.Join(errClaimUnconfirmed, profile.Fail(profile.CleanupUnknown), cleanup)
			}
			return nil, errors.Join(errClaimUnconfirmed, err)
		}
		return fail()
	}
	if s.held[len(s.held)-1].Sync() != nil {
		return fail()
	}
	present := 0
	for _, name := range claims {
		var found unix.Stat_t
		if e := unix.Fstatat(locked, name, &found, unix.AT_SYMLINK_NOFOLLOW); e != nil {
			if errors.Is(e, unix.ENOENT) {
				continue
			}
			return fail()
		}
		p := filepath.Join(original.Path, name)
		at, leaf := locked, name
		if dir := filepath.Dir(name); dir != "." {
			if hold(locked, dir, filepath.Dir(p), false, true) != nil {
				return fail()
			}
			at, leaf = int(s.held[len(s.held)-1].Fd()), filepath.Base(name)
		}
		if hold(at, leaf, p, false, false) != nil {
			return fail()
		}
		present++
	}
	if examine(present) != nil {
		return fail()
	}
	if ctx.Err() != nil || s.Verify() != nil {
		return fail()
	}
	generated := "fresh-" + digest.Of([]byte(generation))
	sweep(ctx, locked, generated, original.ProfileID, original.OwnerUID)
	if ctx.Err() != nil {
		return fail()
	}
	parent := filepath.Join(original.Path, generated)
	// A name that is there is taken, also by a start that failed after this.
	if unix.Mkdirat(locked, generated, 0700) != nil {
		return fail()
	}
	session, sessionStat, e := open(locked, generated, false, true)
	if e != nil {
		return fail()
	}
	if unix.Mkdirat(int(session.Fd()), "chat", 0700) != nil {
		_ = session.Close()
		return fail()
	}
	chat := filepath.Join(parent, "chat")
	child, childStat, e := open(int(session.Fd()), "chat", false, true)
	if e != nil {
		_ = session.Close()
		return fail()
	}
	keep(child, chat, childStat)
	keep(session, parent, sessionStat)
	if hold(locked, ".", original.Path, false, true) != nil {
		return fail()
	}
	for _, f := range s.held[len(s.held)-3:] {
		if f.Sync() != nil {
			return fail()
		}
	}
	st := s.identities[len(s.identities)-3]
	s.root = profile.Root{
		Path:      chat,
		ProfileID: original.ProfileID,
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
		OwnerUID:  st.Uid,
		Mode:      uint32(st.Mode),
	}
	if ctx.Err() != nil || s.Verify() != nil {
		return fail()
	}
	return s, nil
}

// A contested file is not in the session yet. Keep both the lock error
// and any uncertainty about releasing its descriptor.
func releaseClaim(file *os.File, cause error) error {
	if err := file.Close(); err != nil {
		return errors.Join(cause, profile.Fail(profile.CleanupUnknown), err)
	}
	return cause
}
