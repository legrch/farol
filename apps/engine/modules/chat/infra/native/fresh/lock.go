//go:build darwin || linux

package fresh

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

var errSessionsOnly = errors.New("root of fresh sessions")

// ownerClaims names the claims of the three ordinary Chat owners under a root.
func ownerClaims() []string {
	return []string{"chat-handoff.claim", "chat-lifecycle.claim", filepath.Join("chat-results", "chat-results.claim")}
}

// Share admits an ordinary Chat owner that may create a claim in the Chat root
// open as fd, before it creates anything there. It takes the root shared without
// waiting, so the ordinary owners of a start coexist and a live session, which
// holds it exclusive, refuses them. The lock belongs to the open file of fd: the
// caller keeps fd, close-on-exec and never duplicated, as long as it owns the
// root, and closes it after its claim.
//
// A root that only fresh sessions used is refused too: a claim made there would
// leave a partial legacy owner and end every later session.
func Share(ctx context.Context, fd int) error {
	if err := descriptor.Flock(ctx, fd, unix.LOCK_SH); err != nil {
		return err
	}
	for _, name := range ownerClaims() {
		var claim unix.Stat_t
		if unix.Fstatat(fd, name, &claim, unix.AT_SYMLINK_NOFOLLOW) == nil {
			return nil
		}
	}
	return list(ctx, fd, func(name string) error {
		if name == "fresh-session.claim" {
			return errSessionsOnly
		}
		digest, session := strings.CutPrefix(name, "fresh-")
		if raw, err := hex.DecodeString(digest); !session || err != nil || len(raw) != 32 {
			return nil
		}
		var entry unix.Stat_t
		if unix.Fstatat(fd, name, &entry, unix.AT_SYMLINK_NOFOLLOW) != nil || uint32(entry.Mode)&unix.S_IFMT == unix.S_IFDIR {
			return errSessionsOnly
		}
		return nil
	})
}
