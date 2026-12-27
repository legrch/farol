package access

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"golang.org/x/sys/unix"
)

// This injects a symbolic sync receipt error on disposable state. It does not
// reproduce a physical OS sync/close refusal or an installed incident.
func TestConstructorRetainsRestoreSyncCause(t *testing.T) {
	f := fixtureState(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("symbolic restore sync receipt")
	factory := func(root string) (*disk, error) {
		d, err := openDisk(root)
		if err == nil {
			d.syncSnapshot = func(int) error { return cause }
		}
		return d, err
	}
	owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
	if owner != nil {
		owner.Close()
		t.Fatal("failed restore returned an owner")
	}
	if !OutcomeUnknown(err) {
		t.Fatal("restore lost existing publication uncertainty")
	}
	if !errors.Is(err, cause) {
		t.Fatal("restore discarded the original sync cause")
	}
}

// All lost-close fixtures below first close exactly the supplied disposable
// owner and then inject a receipt error. They do not simulate physical OS Close
// refusal, resource exhaustion, or the field incident. There is no FD sweep,
// process limit change, alternate native engine, or production profile access.
type lostCloseReceipt struct{ owner string }

func (*lostCloseReceipt) Error() string { return "private symbolic native close diagnostic" }

type closeProbe struct {
	t           *testing.T
	fds         []int
	files       map[*os.File]int
	fileCalls   int
	fileFaultAt int
	fileCause   error
	fdCauses    []error
	afterFD     func(int)
}

func newCloseProbe(t *testing.T) *closeProbe {
	return &closeProbe{t: t, files: make(map[*os.File]int)}
}
func (p *closeProbe) hooks() nativeCleanup {
	return nativeCleanup{
		closeFD: func(fd int) error {
			p.fds = append(p.fds, fd)
			if err := unix.Close(fd); err != nil {
				p.t.Fatal("closing the exact disposable descriptor failed")
			}
			if p.afterFD != nil {
				p.afterFD(fd)
			}
			if len(p.fds) <= len(p.fdCauses) {
				return p.fdCauses[len(p.fds)-1]
			}
			return nil
		},
		closeFile: func(file *os.File) error {
			p.fileCalls++
			p.files[file]++
			if p.files[file] != 1 {
				p.t.Fatal("retried an already consumed file owner")
			}
			if err := file.Close(); err != nil {
				p.t.Fatal("closing the exact disposable file failed")
			}
			if p.fileCalls == p.fileFaultAt {
				return p.fileCause
			}
			return nil
		},
	}
}

// publishesOnce holds the rename of either system to its two answers.
func publishesOnce(t *testing.T) {
	t.Helper()
	directory := privateAccessRoot(t)
	for _, name := range []string{"first", "second"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := unix.Open(directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := unix.Close(dir); err != nil {
			t.Error(err)
		}
	}()
	if err := publish(dir, "first", stateName); err != nil {
		t.Fatal(err)
	}
	if err := publish(dir, "second", stateName); !errors.Is(err, unix.EEXIST) {
		t.Fatal("a taken name was replaced", err)
	}
	if raw, err := os.ReadFile(filepath.Join(directory, stateName)); err != nil || string(raw) != "first" {
		t.Fatal(string(raw), err)
	}
}

func privateAccessRoot(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("canonical disposable temp root unavailable")
	}
	root := filepath.Join(base, "access")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal("disposable access root unavailable")
	}
	return root
}
func safeStoreError(t *testing.T, err error) {
	t.Helper()
	if err == nil || err.Error() != unavailable().Error() {
		t.Fatal("expected only classified store error text")
	}
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
}
func assertConsumed(t *testing.T, d *disk, p *closeProbe, count int) {
	t.Helper()
	if d.dir != -1 || d.lock != -1 || len(p.fds) != count {
		t.Fatal("did not consume each owned descriptor exactly once")
	}
	first := d.close()
	if again := d.close(); again != first || len(p.fds) != count {
		t.Fatal("close retried an owner or changed its receipt")
	}
}

func TestConstructorCleanupReceiptRequiresExplicitEvidence(t *testing.T) {
	for _, err := range []error{nil, unavailable(), errors.New("unrelated refusal"), &CommitFailure{Unknown: true}} {
		if ConstructorCleanup(err) != ConstructorCleanupUnreported {
			t.Fatal("absence of a cleanup receipt became confirmation")
		}
	}
	root := privateAccessRoot(t)
	for _, constructor := range []func(string, Binding, port.Clock) (*Store, error){Create, Open} {
		for _, invalid := range []struct {
			binding Binding
			clock   port.Clock
		}{{Binding{}, newClock()}, {testBinding, nil}} {
			owner, err := constructor(root, invalid.binding, invalid.clock)
			if owner != nil || ConstructorCleanup(err) != ConstructorCleanupNotAcquired || CleanupUnknown(err) {
				t.Fatal("validation refusal did not explicitly report no acquisition")
			}
			safeStoreError(t, err)
		}
	}
	missing := filepath.Join(root, "missing")
	owner, err := Open(missing, testBinding, newClock())
	var pathErr *os.PathError
	if owner != nil || ConstructorCleanup(err) != ConstructorCleanupNotAcquired || !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pathErr) {
		t.Fatal("pre-acquisition refusal lost its status or native cause")
	}
	safeStoreError(t, err)
	owner, err = Open(root, testBinding, newClock())
	if owner != nil || ConstructorCleanup(fmt.Errorf("wrapped: %w", err)) != ConstructorCleanupConfirmed || CleanupUnknown(err) || !errors.Is(err, unix.ENOENT) {
		t.Fatal("known-clean missing-state refusal was not explicit")
	}
	safeStoreError(t, err)
	// The missing state still cannot be restored, even after confirmed cleanup.
	owner, err = Open(root, testBinding, newClock())
	if owner != nil || err == nil {
		t.Fatal("cleanup classification fabricated a restorable state")
	}
}

func TestOpenDiskConstructorFailureClosesOnlyAcquiredDescriptions(t *testing.T) {
	for _, kind := range []string{"directory-mode", "lock-symlink", "lock-mode", "competing-owner"} {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/lost=%t", kind, lost), func(t *testing.T) {
				f := fixtureState(t)
				if kind != "competing-owner" {
					if err := f.store.Close(); err != nil {
						t.Fatal("control owner did not close")
					}
				}
				lock := filepath.Join(f.root, lockName)
				switch kind {
				case "directory-mode":
					if err := os.Chmod(f.root, 0750); err != nil {
						t.Fatal("mode setup failed")
					}
				case "lock-symlink":
					if err := os.Remove(lock); err != nil {
						t.Fatal("lock fixture removal failed")
					}
					if err := os.Symlink(filepath.Join(f.home, "foreign"), lock); err != nil {
						t.Fatal("lock fixture symlink failed")
					}
				case "lock-mode":
					if err := os.Chmod(lock, 0644); err != nil {
						t.Fatal("lock mode setup failed")
					}
				}
				borrowed, err := os.CreateTemp(f.home, "borrowed-")
				if err != nil {
					t.Fatal("borrowed control unavailable")
				}
				defer borrowed.Close()
				p := newCloseProbe(t)
				lockCause, dirCause := &lostCloseReceipt{"lock"}, &lostCloseReceipt{"directory"}
				if lost {
					p.fdCauses = []error{lockCause, dirCause}
				}
				d, err := openDiskWithCleanup(f.root, p.hooks())
				if d != nil {
					d.close()
					t.Fatal("unsafe constructor returned an owner")
				}
				want, count := ConstructorCleanupConfirmed, 2
				if kind == "directory-mode" || kind == "lock-symlink" {
					count = 1
				}
				if lost {
					want = ConstructorCleanupUnknown
				}
				if ConstructorCleanup(err) != want || CleanupUnknown(err) != lost || OutcomeUnknown(err) || len(p.fds) != count {
					t.Fatal("constructor cleanup receipt disagrees with acquired ownership")
				}
				safeStoreError(t, err)
				if lost && (!errors.Is(err, lockCause) || (count == 2 && !errors.Is(err, dirCause))) {
					t.Fatal("constructor discarded a cleanup cause")
				}
				if kind == "lock-symlink" && !errors.Is(err, unix.ELOOP) {
					t.Fatal("lock open cause lost")
				}
				if kind == "competing-owner" {
					if !errors.Is(err, unix.EWOULDBLOCK) {
						t.Fatal("lock contention cause lost")
					}
					if status(t, f.store).Revision != 0 {
						t.Fatal("competing cleanup disturbed original owner")
					}
					other, err := Open(f.root, testBinding, f.clock)
					if other != nil {
						other.Close()
						t.Fatal("foreign lock was released")
					}
					if err == nil {
						t.Fatal("foreign lock no longer protects the store")
					}
				}
				if _, err := borrowed.Write([]byte("still owned by caller")); err != nil {
					t.Fatal("cleanup touched a borrowed handle")
				}
			})
		}
	}
}

// These tests use disposable profiles and do not open a Store or a real profile.
func TestClaimExisting(t *testing.T) {
	root := privateAccessRoot(t)
	lock := filepath.Join(root, lockName)
	if claim, err := ClaimExisting(context.Background(), root); err == nil || claim != nil {
		t.Fatal("missing lock accepted")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("missing lock changed root: %v %v", entries, err)
	}
	if err := os.WriteFile(lock, []byte("witness"), 0600); err != nil {
		t.Fatal(err)
	}
	ordinary, err := openDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	if claim, err := ClaimExisting(context.Background(), root); err == nil || claim != nil {
		t.Fatal("ordinary holder did not exclude claim")
	}
	if err := ordinary.close(); err != nil {
		t.Fatal(err)
	}
	claim, err := ClaimExisting(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := openDisk(root); err == nil {
		d.close()
		t.Fatal("claim did not exclude ordinary holder")
	}
	if err := claim.Check(); err != nil {
		t.Fatal(err)
	}
	if err := claim.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(lock)
	if err != nil || string(data) != "witness" {
		t.Fatalf("lock changed: %q %v", data, err)
	}
	entries, err = os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected state: %v %v", entries, err)
	}
}

func TestClaimExistingReplacedIdentity(t *testing.T) {
	for _, replace := range []string{"directory", "lock"} {
		t.Run(replace, func(t *testing.T) {
			parent, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(parent, "profile")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, lockName), nil, 0600); err != nil {
				t.Fatal(err)
			}
			claim, err := ClaimExisting(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer claim.Close()
			if replace == "directory" {
				if err := os.Rename(root, root+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Rename(filepath.Join(root, lockName), filepath.Join(root, "old")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, lockName), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := claim.Check(); err == nil {
				t.Fatal("replacement accepted")
			}
		})
	}
}

func TestClaimExistingConcurrentCopies(t *testing.T) {
	root := privateAccessRoot(t)
	if err := os.WriteFile(filepath.Join(root, lockName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	claim, err := ClaimExisting(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	copy := *claim
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				_ = claim.Check()
			} else {
				_ = copy.Close()
			}
		}(i)
	}
	wg.Wait()
	if err := claim.Check(); err == nil {
		t.Fatal("closed claim accepted")
	}
	if err := claim.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := openDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.close(); err != nil {
		t.Fatal(err)
	}
}

// Duplicate shares the held open file description, without reopening the path.
func TestClaimDuplicateRetainsLock(t *testing.T) {
	root := privateAccessRoot(t)
	if err := os.WriteFile(filepath.Join(root, lockName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	claim, err := ClaimExisting(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := claim.Duplicate()
	if err != nil {
		t.Fatal(err)
	}
	flags, err := unix.FcntlInt(duplicate.Fd(), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("duplicate lacks close-on-exec", err)
	}
	if err := claim.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := ClaimExisting(context.Background(), root); err == nil {
		other.Close()
		t.Fatal("duplicate did not retain lock")
	}
	if err := duplicate.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := ClaimExisting(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestClaimDuplicateRejectsInvalid(t *testing.T) {
	for _, claim := range []*Claim{nil, {}, {state: &claimState{}}} {
		if file, err := claim.Duplicate(); err == nil || file != nil {
			t.Fatal("invalid claim accepted")
		}
	}
	for _, replacement := range []string{"closed", "lock", "directory"} {
		t.Run(replacement, func(t *testing.T) {
			root := privateAccessRoot(t)
			lock := filepath.Join(root, lockName)
			if err := os.WriteFile(lock, nil, 0600); err != nil {
				t.Fatal(err)
			}
			claim, err := ClaimExisting(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer claim.Close()
			switch replacement {
			case "closed":
				if err := claim.Close(); err != nil {
					t.Fatal(err)
				}
			case "lock":
				if err := os.Rename(lock, lock+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(lock, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Rename(root, root+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if file, err := claim.Duplicate(); err == nil || file != nil {
				t.Fatal("invalid identity accepted")
			}
		})
	}
}
