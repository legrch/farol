//go:build darwin || linux

package fresh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/legrch/farol/pkg/kernel/domain/id"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Acquire claims root for one new session and creates its Chat root. Either
// every claim is held on return or none is. The caller holds generation to the
// wire "id" rule; the check here is only the floor of an opaque identifier.
func Acquire(ctx context.Context, original profile.Root, generation string) (*Session, error) {
	if ctx == nil || ctx.Err() != nil || !id.Valid(generation) {
		return nil, errors.New("FRESH_SESSION_INPUT_INVALID")
	}
	s := &Session{}
	fail := func() (*Session, error) {
		return nil, errors.Join(errors.New("FRESH_SESSION_CLAIM_UNCONFIRMED"), s.Close())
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
			return errors.New("unsafe claim")
		}
		if !directory && unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
			_ = f.Close()
			return errors.New("busy claim")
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
	if hold(filepath.Join(original.Path, "fresh-session.claim"), true, false) != nil {
		return fail()
	}
	if s.held[len(s.held)-1].Sync() != nil {
		return fail()
	}
	claims := []string{"chat-handoff.claim", "chat-lifecycle.claim", filepath.Join("chat-results", "chat-results.claim")}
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
	// A partial legacy owner cannot be interpreted as an unused resource.
	if present != 0 && present != len(claims) {
		return fail()
	}
	entries, e := os.ReadDir(original.Path)
	if e != nil || len(entries) > 1024 {
		return fail()
	}
	if present == 0 {
		for _, entry := range entries {
			name := entry.Name()
			if name != "fresh-session.claim" && !(len(name) == 70 && name[:6] == "fresh-") {
				return fail()
			}
		}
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
