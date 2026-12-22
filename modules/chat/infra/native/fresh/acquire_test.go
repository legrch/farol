//go:build darwin || linux

package fresh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

const (
	claimText = "FRESH_SESSION_CLAIM_UNCONFIRMED"
	inputText = "FRESH_SESSION_INPUT_INVALID"
)

var legacyClaims = []string{"chat-handoff.claim", "chat-lifecycle.claim", filepath.Join("chat-results", "chat-results.claim")}

func claimRoot(t *testing.T, legacy ...string) profile.Root {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(path, "chat")
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range legacy {
		p := filepath.Join(path, name)
		if dir := filepath.Dir(p); dir != path {
			if err = os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err = os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err = unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	return profile.Root{Path: path, ProfileID: "profile-1", Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid, Mode: uint32(st.Mode)}
}

// lockFree reports whether an independent open file can take the flock.
func lockFree(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
}

func allFree(t *testing.T, root profile.Root, names ...string) {
	t.Helper()
	for _, name := range names {
		p := filepath.Join(root.Path, name)
		if _, err := os.Lstat(p); err == nil && !lockFree(t, p) {
			t.Fatal("claim lock retained", name)
		}
	}
}

func acquireRefused(t *testing.T, root profile.Root, generation string) {
	t.Helper()
	s, err := Acquire(context.Background(), root, generation)
	if s != nil || err == nil || err.Error() != claimText {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("want refusal %s, got %v", claimText, err)
	}
}

func nothingCreated(t *testing.T, root profile.Root) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(root.Path, "fresh-*", "chat"))
	if err != nil || len(matches) != 0 {
		t.Fatal("refused claim created Chat state", matches, err)
	}
}

func TestAcquireOwnsNewChatRootUntilClose(t *testing.T) {
	root := claimRoot(t, legacyClaims...)
	s, err := Acquire(context.Background(), root, "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id := sha256.Sum256([]byte("generation-1"))
	want := filepath.Join(root.Path, "fresh-"+hex.EncodeToString(id[:]), "chat")
	var st unix.Stat_t
	if err = unix.Lstat(want, &st); err != nil {
		t.Fatal(err)
	}
	if got := s.Root(); got != (profile.Root{Path: want, ProfileID: root.ProfileID, Device: uint64(st.Dev), Inode: uint64(st.Ino), OwnerUID: st.Uid, Mode: uint32(st.Mode)}) || uint32(st.Mode) != unix.S_IFDIR|0700 {
		t.Fatal("new root differs from the created directory", got)
	}
	claims := append([]string{"fresh-session.claim"}, legacyClaims...)
	for _, name := range claims {
		if lockFree(t, filepath.Join(root.Path, name)) {
			t.Fatal("claim not locked", name)
		}
	}
	if err = s.Verify(); err != nil {
		t.Fatal(err)
	}
	// A second owner is refused while the claim is held, and takes nothing over.
	acquireRefused(t, root, "generation-2")
	if err = s.Verify(); err != nil {
		t.Fatal("refused second owner disturbed the first", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal("close is not idempotent", err)
	}
	if err = s.Verify(); err == nil || err.Error() != claimText {
		t.Fatal("released claim verified", err)
	}
	allFree(t, root, claims...)
	// Generation names are exclusive for ever; another one is admitted.
	acquireRefused(t, root, "generation-1")
	allFree(t, root, claims...)
	next, err := Acquire(context.Background(), root, "generation-2")
	if err != nil {
		t.Fatal(err)
	}
	if err = next.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireRefusesInvalidInputWithoutEffect(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, in := range map[string]struct {
		ctx        context.Context
		generation string
	}{
		"nil context": {nil, "generation"},
		"cancelled":   {cancelled, "generation"},
		"empty":       {context.Background(), ""},
		"space":       {context.Background(), "a b"},
		"oversized":   {context.Background(), strings.Repeat("a", 121)},
	} {
		t.Run(name, func(t *testing.T) {
			root := claimRoot(t)
			s, err := Acquire(in.ctx, root, in.generation)
			if s != nil || err == nil || err.Error() != inputText {
				t.Fatal("invalid input admitted", err)
			}
			if _, err = os.Lstat(filepath.Join(root.Path, "fresh-session.claim")); !os.IsNotExist(err) {
				t.Fatal("invalid input created a claim", err)
			}
		})
	}
}

func TestAcquireReleasesEverythingWhenOneClaimIsBusy(t *testing.T) {
	for _, busy := range append([]string{"fresh-session.claim"}, legacyClaims...) {
		t.Run(filepath.Base(busy), func(t *testing.T) {
			root := claimRoot(t, append([]string{"fresh-session.claim"}, legacyClaims...)...)
			f, err := os.Open(filepath.Join(root.Path, busy))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			acquireRefused(t, root, "generation")
			for _, name := range append([]string{"fresh-session.claim"}, legacyClaims...) {
				if name != busy && !lockFree(t, filepath.Join(root.Path, name)) {
					t.Fatal("partially acquired claim retained", name)
				}
			}
			nothingCreated(t, root)
		})
	}
}

func TestAcquireRefusesUnsafeOriginal(t *testing.T) {
	entry := "fresh-" + strings.Repeat("a", 64)
	for name, change := range map[string]func(*testing.T, *profile.Root){
		"wrong device": func(_ *testing.T, r *profile.Root) { r.Device++ },
		"wrong inode":  func(_ *testing.T, r *profile.Root) { r.Inode++ },
		"wrong owner":  func(_ *testing.T, r *profile.Root) { r.OwnerUID++ },
		"unclean path": func(_ *testing.T, r *profile.Root) { r.Path += "/" },
		"linked path": func(t *testing.T, r *profile.Root) {
			alias := r.Path + "-alias"
			if err := os.Symlink(r.Path, alias); err != nil {
				t.Fatal(err)
			}
			r.Path = alias
		},
		"open root mode": func(t *testing.T, r *profile.Root) {
			if err := os.Chmod(r.Path, 0755); err != nil {
				t.Fatal(err)
			}
		},
		"hard linked claim": func(t *testing.T, r *profile.Root) {
			claim := filepath.Join(r.Path, "fresh-session.claim")
			if err := os.WriteFile(claim, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(claim, r.Path+"-second"); err != nil {
				t.Fatal(err)
			}
		},
		"partial legacy claims": func(t *testing.T, r *profile.Root) {
			if err := os.WriteFile(filepath.Join(r.Path, "chat-handoff.claim"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
		"unexplained entry": func(t *testing.T, r *profile.Root) {
			if err := os.WriteFile(filepath.Join(r.Path, "journal"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
		"short fresh entry": func(t *testing.T, r *profile.Root) {
			if err := os.Mkdir(filepath.Join(r.Path, entry[:69]), 0700); err != nil {
				t.Fatal(err)
			}
		},
		"over the entry bound": func(t *testing.T, r *profile.Root) {
			earlierSessions(t, r.Path, 1024)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := claimRoot(t)
			original := root
			change(t, &root)
			acquireRefused(t, root, "generation")
			allFree(t, original, "fresh-session.claim", "chat-handoff.claim")
			nothingCreated(t, original)
		})
	}
}

func earlierSessions(t *testing.T, path string, n int) {
	t.Helper()
	for i := range n {
		if err := os.Mkdir(filepath.Join(path, fmt.Sprintf("fresh-%064d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
}

// The bound counts the claim itself: 1023 earlier sessions plus it are admitted.
func TestAcquireAdmitsEarlierSessionsUpToTheBound(t *testing.T) {
	root := claimRoot(t)
	earlierSessions(t, root.Path, 1023)
	s, err := Acquire(context.Background(), root, "generation")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
}
