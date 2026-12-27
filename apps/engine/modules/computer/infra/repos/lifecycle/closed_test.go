//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"golang.org/x/sys/unix"
)

func existingLifetime(t *testing.T, r *Repo) {
	t.Helper()
	l, err := r.Lock(context.Background(), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestClaimClosedRequiresExistingAuthority(t *testing.T) {
	for _, directory := range []bool{false, true} {
		t.Run(map[bool]string{false: "no directory", true: "no lock"}[directory], func(t *testing.T) {
			r := fixture(t)
			if directory {
				if err := r.Ensure(); err != nil {
					t.Fatal(err)
				}
			}
			if claim, err := r.ClaimClosed(context.Background()); err == nil {
				_ = claim.Release()
				t.Fatal("claimed without an existing lifetime lock")
			}
			if _, err := os.Lstat(filepath.Join(r.directory, domain.Lock)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("claim created a lock", err)
			}
			if !directory {
				if _, err := os.Lstat(r.directory); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("claim created a directory", err)
				}
			}
		})
	}
}

func TestClaimClosedHonorsCancellation(t *testing.T) {
	r := fixture(t)
	existingLifetime(t, r)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if claim, err := r.ClaimClosed(ctx); err == nil {
		_ = claim.Release()
		t.Fatal("claimed with a cancelled context")
	}
	member, err := r.Lock(context.Background(), false, 0)
	if err != nil {
		t.Fatal("cancelled claim retained the lock", err)
	}
	if err := member.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestClaimClosedAndMemberExcludeEachOther(t *testing.T) {
	r := fixture(t)
	ctx := context.Background()
	member, err := r.Lock(ctx, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if claim, err := r.ClaimClosed(ctx); err == nil {
		_ = claim.Release()
		t.Fatal("claimed while a member held the lock")
	}
	if err := member.Release(); err != nil {
		t.Fatal(err)
	}
	claim, err := r.ClaimClosed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := claim.Check(); err != nil {
		t.Fatal(err)
	}
	if member, err := r.Lock(ctx, false, 0); err == nil {
		_ = member.Release()
		t.Fatal("member entered while the closed claim was held")
	}
	if err := claim.Release(); err != nil {
		t.Fatal(err)
	}
	member, err = r.Lock(ctx, false, 0)
	if err != nil {
		t.Fatal("member refused after release", err)
	}
	if err := member.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestClaimClosedDetectsReplacementWithoutDeletingIt(t *testing.T) {
	for _, target := range []string{"lock", "directory", "root"} {
		t.Run(target, func(t *testing.T) {
			r := fixture(t)
			existingLifetime(t, r)
			claim, err := r.ClaimClosed(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = claim.Release() }()
			path := filepath.Join(r.directory, domain.Lock)
			if target == "directory" {
				path = r.directory
			} else if target == "root" {
				path = r.root
			}
			old := path + "-original"
			if err := os.Rename(path, old); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(old) })
			var sentinel string
			if target == "lock" {
				sentinel = path
			} else {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				sentinel = filepath.Join(path, "foreign")
			}
			if err := os.WriteFile(sentinel, []byte("foreign"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := claim.Check(); err == nil {
				t.Fatal("replacement accepted")
			}
			// Releasing the original descriptor must preserve the lost
			// claim as an error even if the caller ignored Check.
			if err := claim.Release(); !errors.Is(err, domain.ErrLock) {
				t.Fatal("lost lifetime reported as clean", err)
			}
			if got, err := os.ReadFile(sentinel); err != nil || string(got) != "foreign" {
				t.Fatal("replacement changed", string(got), err)
			}
		})
	}
}

func TestClaimDuplicateRetainsExclusion(t *testing.T) {
	r := fixture(t)
	existingLifetime(t, r)
	claim, err := r.ClaimClosed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := claim.Duplicate()
	if err != nil {
		t.Fatal(err)
	}
	defer duplicate.Close()
	flags, err := unix.FcntlInt(duplicate.Fd(), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("duplicate must be close-on-exec", flags, err)
	}
	if err := claim.Release(); err != nil {
		t.Fatal(err)
	}
	if other, err := r.ClaimClosed(context.Background()); err == nil {
		_ = other.Release()
		t.Fatal("duplicate did not retain exclusive claim")
	}
	if member, err := r.Lock(context.Background(), false, 0); err == nil {
		_ = member.Release()
		t.Fatal("duplicate did not exclude member")
	}
	if err := duplicate.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := r.ClaimClosed(context.Background())
	if err != nil {
		t.Fatal("duplicate close did not release claim", err)
	}
	if err := other.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := claim.Duplicate(); !errors.Is(err, domain.ErrLock) {
		t.Fatal("closed claim duplicated", err)
	}
}

func TestClaimDuplicateRejectsInvalidOrReplaced(t *testing.T) {
	var nilClaim *Claim
	if _, err := nilClaim.Duplicate(); !errors.Is(err, domain.ErrLock) {
		t.Fatal("nil claim duplicated", err)
	}
	if _, err := (&Claim{}).Duplicate(); !errors.Is(err, domain.ErrLock) {
		t.Fatal("empty claim duplicated", err)
	}
	for _, target := range []string{"lock", "directory", "root"} {
		t.Run(target, func(t *testing.T) {
			r := fixture(t)
			existingLifetime(t, r)
			claim, err := r.ClaimClosed(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = claim.Release() }()
			path := filepath.Join(r.directory, domain.Lock)
			if target == "directory" {
				path = r.directory
			} else if target == "root" {
				path = r.root
			}
			old := path + "-original"
			if err := os.Rename(path, old); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(old) })
			if target == "lock" {
				err = os.WriteFile(path, []byte("foreign"), 0o600)
			} else {
				err = os.Mkdir(path, 0o700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if duplicate, err := claim.Duplicate(); err == nil {
				_ = duplicate.Close()
				t.Fatal("replaced claim duplicated")
			}
		})
	}
}

// The owned updater will accept precisely 0600 for the inherited file.
// Fail before preparing work even when the ordinary member accepts this file.
func TestClaimClosedRejectsIncompatibleHelperMode(t *testing.T) {
	r := fixture(t)
	existingLifetime(t, r)
	if err := os.Chmod(filepath.Join(r.directory, domain.Lock), 0700); err != nil {
		t.Fatal(err)
	}
	if c, err := r.ClaimClosed(t.Context()); err == nil {
		_ = c.Release()
		t.Fatal("accepted a lifetime lock the helper would refuse")
	}
}
