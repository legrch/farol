//go:build darwin || linux

package fresh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/legrch/farol/pkg/kernel/domain/id"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

var (
	errUnexplainedEntry = errors.New("unexplained entry")
	errInputInvalid     = errors.New("FRESH_SESSION_INPUT_INVALID")
	errClaimUnsafe      = errors.New("unsafe claim")
	errClaimBusy        = errors.New("busy claim")
)

// scanBatch bounds the names held at once while the root is listed.
const scanBatch = 128

// list visits the names under the pinned root a batch at a time. Every session
// leaves its directory and history is append-only, so there is no total ceiling
// to apply.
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
func Acquire(ctx context.Context, original profile.Root, generation string) (*Session, error) {
	if ctx == nil || ctx.Err() != nil || !id.Valid(generation) {
		return nil, errInputInvalid
	}
	s := &Session{}
	fail := func() (*Session, error) {
		return nil, errors.Join(errClaimUnconfirmed, s.Close())
	}
	hold := func(name string, create bool, directory bool) error {
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
		if create {
			flags = unix.O_RDWR | unix.O_CREAT | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
		}
		if directory {
			flags |= unix.O_DIRECTORY
		}
		fd, e := unix.Open(name, flags, 0600)
		if e != nil {
			return e
		}
		f := os.NewFile(uintptr(fd), "fresh-session-claim")
		var st unix.Stat_t
		mode := uint32(unix.S_IFREG | 0600)
		if directory {
			mode = unix.S_IFDIR | 0700
		}
		if unix.Fstat(fd, &st) != nil || uint32(st.Mode) != mode || st.Uid != original.OwnerUID || (!directory && st.Nlink != 1) {
			_ = f.Close()
			return errClaimUnsafe
		}
		if !directory && unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
			_ = f.Close()
			return errClaimBusy
		}
		s.held = append(s.held, f)
		s.names = append(s.names, name)
		s.identities = append(s.identities, st)
		return nil
	}
	if filepath.Clean(original.Path) != original.Path {
		return fail()
	}
	canonical, e := filepath.EvalSymlinks(original.Path)
	if e != nil || canonical != original.Path {
		return fail()
	}
	if hold(original.Path, false, true) != nil {
		return fail()
	}
	root := s.identities[0]
	if uint64(root.Dev) != original.Device || uint64(root.Ino) != original.Inode {
		return fail()
	}
	// Before the first create: ordinary owners hold this directory shared (see
	// Share). The lock goes with the root's descriptor, which Close releases last.
	if unix.Flock(int(s.held[0].Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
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
		return list(ctx, int(s.held[0].Fd()), func(name string) error {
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
	switch e := unix.Fstatat(int(s.held[0].Fd()), "fresh-session.claim", &existing, unix.AT_SYMLINK_NOFOLLOW); {
	case errors.Is(e, unix.ENOENT):
		present := 0
		for _, name := range claims {
			var claim unix.Stat_t
			e := unix.Fstatat(int(s.held[0].Fd()), name, &claim, unix.AT_SYMLINK_NOFOLLOW)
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
	if hold(filepath.Join(original.Path, "fresh-session.claim"), true, false) != nil {
		return fail()
	}
	if s.held[len(s.held)-1].Sync() != nil {
		return fail()
	}
	present := 0
	for _, name := range claims {
		p := filepath.Join(original.Path, name)
		if _, e := os.Lstat(p); e != nil {
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			return fail()
		}
		if name == filepath.Join("chat-results", "chat-results.claim") && hold(filepath.Dir(p), false, true) != nil {
			return fail()
		}
		if hold(p, false, false) != nil {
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
	digest := sha256.Sum256([]byte(generation))
	parent := filepath.Join(original.Path, "fresh-"+hex.EncodeToString(digest[:]))
	// Exclusive append-only names: failed initialization is retained, never reused.
	if os.Mkdir(parent, 0700) != nil {
		return fail()
	}
	chat := filepath.Join(parent, "chat")
	if os.Mkdir(chat, 0700) != nil {
		return fail()
	}
	for _, p := range []string{chat, parent, original.Path} {
		if hold(p, false, true) != nil {
			return fail()
		}
		if s.held[len(s.held)-1].Sync() != nil {
			return fail()
		}
	}
	st := s.identities[len(s.identities)-3]
	s.root = profile.Root{Path: chat, ProfileID: original.ProfileID, Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid, Mode: uint32(st.Mode)}
	if ctx.Err() != nil || s.Verify() != nil {
		return fail()
	}
	return s, nil
}
