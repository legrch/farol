//go:build darwin || linux

package fresh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	return profile.Root{
		Path:      path,
		ProfileID: "profile-1",
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
		OwnerUID:  st.Uid,
		Mode:      uint32(st.Mode),
	}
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
	if s != nil || !errors.Is(err, errClaimUnconfirmed) {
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
	if got := s.Root(); got != (profile.Root{
		Path:      want,
		ProfileID: root.ProfileID,
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
		OwnerUID:  st.Uid,
		Mode:      uint32(st.Mode),
	}) || uint32(st.Mode) != unix.S_IFDIR|0700 {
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
	// The name of a session that is still there is taken; another one is admitted.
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

// earlierSessions are sessions that hold something, so that no start removes them.
func earlierSessions(t *testing.T, path string, n int) {
	t.Helper()
	for i := range n {
		session := filepath.Join(path, fmt.Sprintf("fresh-%064d", i))
		if err := os.Mkdir(session, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(session, "note"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// A session that holds something keeps its directory, so a long-used profile must
// keep starting: no number of earlier sessions is a ceiling.
func TestAcquireStartsAgainOnALongUsedProfile(t *testing.T) {
	root := claimRoot(t)
	earlierSessions(t, root.Path, 1023)
	for _, generation := range []string{"generation-1", "generation-2"} {
		s, err := Acquire(context.Background(), root, generation)
		if err != nil {
			t.Fatal(generation, err)
		}
		if kept, err := filepath.Glob(filepath.Join(root.Path, "fresh-*", "note")); err != nil || len(kept) != 1023 {
			t.Fatal(generation, "met or left another root:", len(kept), err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// The retirement history keeps up to 1,024 file pairs beside the sessions.
func TestAcquireAdmitsAFullHandoffHistory(t *testing.T) {
	root := claimRoot(t, legacyClaims...)
	for i := 1; i <= 1024; i++ {
		for _, kind := range []string{"attempt", "commit"} {
			if err := os.WriteFile(filepath.Join(root.Path, fmt.Sprintf("chat-handoff-%04d.%s", i, kind)), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	s, err := Acquire(context.Background(), root, "generation")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
}

// expiring is live for its first reads of Err and cancelled from then on.
type expiring struct {
	context.Context
	left  int
	reads int
}

func (c *expiring) Err() error {
	c.reads++
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

func TestAcquireStopsAtACancellationBetweenScanBatches(t *testing.T) {
	root := claimRoot(t)
	earlierSessions(t, root.Path, 1000)
	// Admitted on entry and for the first batch, cancelled before the second.
	ctx := &expiring{
		Context: context.Background(),
		left:    2,
	}
	s, err := Acquire(ctx, root, "generation")
	if s != nil || err == nil || err.Error() != claimText || ctx.reads != 3 {
		t.Fatal("scan outlived its caller", err, ctx.reads)
	}
	nothingCreated(t, root)
	allFree(t, root, "fresh-session.claim")
}

// An entry far into the listing is held to the same rule as the first one.
func TestAcquireRefusesAnUnexplainedEntryInALateBatch(t *testing.T) {
	root := claimRoot(t)
	earlierSessions(t, root.Path, 600)
	beyondFirst := func(name string) bool {
		f, err := os.Open(root.Path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		first, err := f.Readdirnames(256)
		if err != nil {
			t.Fatal(err)
		}
		return !slices.Contains(first, name)
	}
	// Listing order is the file system's own, so pick a name it lists late.
	for i := 0; ; i++ {
		name := fmt.Sprintf("journal-%d", i)
		p := filepath.Join(root.Path, name)
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if beyondFirst(name) {
			break
		}
		if err := os.Remove(p); err != nil || i == 64 {
			t.Fatal("no name is listed late", err)
		}
	}
	acquireRefused(t, root, "generation")
	nothingCreated(t, root)
	allFree(t, root, "fresh-session.claim")
}

// An ordinary owner holds the Chat root shared from before its first create, so
// a session refuses beside it while the root still looks unused.
func TestAcquireRefusesBesideAnOrdinaryOwnerWithoutCreating(t *testing.T) {
	root := claimRoot(t)
	f, err := os.Open(root.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	acquireRefused(t, root, "generation")
	if entries, err := os.ReadDir(root.Path); err != nil || len(entries) != 0 {
		t.Fatal("refused session created state", entries, err)
	}
}

func TestAcquireHoldsTheRootExclusivelyUntilClose(t *testing.T) {
	root := claimRoot(t)
	s, err := Acquire(context.Background(), root, "generation")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(root.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB) == nil {
		t.Fatal("an ordinary owner could join a live session")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		t.Fatal("closed session still holds the root", err)
	}
}

// A refusal must not leave the session claim behind: in a root without legacy
// claims that claim alone would refuse every ordinary owner from then on.
func TestAcquireRefusesBeforeCreatingItsClaim(t *testing.T) {
	for name, tc := range map[string]struct {
		legacy []string
		file   string
	}{
		"unrelated file": {file: "journal"},
		"partial claims": {legacy: []string{"chat-handoff.claim"}},
		"results claim":  {legacy: []string{filepath.Join("chat-results", "chat-results.claim")}},
	} {
		t.Run(name, func(t *testing.T) {
			root := claimRoot(t, tc.legacy...)
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(root.Path, tc.file), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			acquireRefused(t, root, "generation")
			if _, err := os.Lstat(filepath.Join(root.Path, "fresh-session.claim")); !os.IsNotExist(err) {
				t.Fatal("refused session created its claim", err)
			}
		})
	}
}

// swapping replaces the root at the first look at the context after the root's
// lock is taken and before the session claim exists: the listing made there.
type swapping struct {
	context.Context
	reads int
	swap  func()
}

func (c *swapping) Err() error {
	if c.reads++; c.reads == 2 {
		c.swap()
	}
	return nil
}

// What was locked is what gets written: a root that takes the locked one's name
// is left as it is.
func TestAcquireWritesNothingIntoAReplacedRoot(t *testing.T) {
	root := claimRoot(t)
	ctx := &swapping{
		Context: context.Background(),
		swap: func() {
			if err := os.Rename(root.Path, root.Path+".locked"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(root.Path, 0700); err != nil {
				t.Fatal(err)
			}
		},
	}
	s, err := Acquire(ctx, root, "generation")
	if s != nil || !errors.Is(err, errClaimUnconfirmed) {
		t.Fatal("replaced root admitted", err)
	}
	if entries, err := os.ReadDir(root.Path); err != nil || len(entries) != 0 {
		t.Fatal("replacement was written to", entries, err)
	}
}

func TestReleaseClaimPreservesAnUncertainClose(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "claim")
	if err != nil {
		t.Fatal(err)
	}
	if err := releaseClaim(file, unix.EWOULDBLOCK); err != unix.EWOULDBLOCK {
		t.Fatal(err)
	}
	err = releaseClaim(file, unix.EWOULDBLOCK)
	if !errors.Is(err, unix.EWOULDBLOCK) || !errors.Is(err, profile.CleanupUnknown) || !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}
