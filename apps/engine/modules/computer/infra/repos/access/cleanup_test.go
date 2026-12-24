package access

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"golang.org/x/sys/unix"
)

func TestConstructorRetainsPrimaryAndEveryCleanupCause(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("lost=%t", lost), func(t *testing.T) {
			f := fixtureState(t)
			if err := f.store.Close(); err != nil {
				t.Fatal("control close failed")
			}
			p := newCloseProbe(t)
			lockCause, dirCause := &lostCloseReceipt{"lock"}, &lostCloseReceipt{"directory"}
			if lost {
				p.fdCauses = []error{lockCause, dirCause}
			}
			primary := &os.PathError{Op: "sync", Path: "private symbolic native diagnostic", Err: unix.EIO}
			var opened *disk
			factory := func(root string) (*disk, error) {
				d, err := openDiskWithCleanup(root, p.hooks())
				if err == nil {
					opened = d
					d.syncSnapshot = func(int) error { return primary }
				}
				return d, err
			}
			owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
			if owner != nil {
				owner.Close()
				t.Fatal("failed restore returned authority")
			}
			want := ConstructorCleanupConfirmed
			if lost {
				want = ConstructorCleanupUnknown
			}
			var native *os.PathError
			if ConstructorCleanup(err) != want || CleanupUnknown(err) != lost || !OutcomeUnknown(err) || !errors.Is(err, primary) || !errors.Is(err, unix.EIO) || !errors.As(err, &native) || native != primary {
				t.Fatal("restore lost its primary cause, uncertainty, or explicit cleanup status")
			}
			if lost {
				var receipt *lostCloseReceipt
				if !errors.Is(err, lockCause) || !errors.Is(err, dirCause) || !errors.As(err, &receipt) {
					t.Fatal("restore discarded one of its cleanup causes")
				}
			}
			safeStoreError(t, err)
			assertConsumed(t, opened, p, 2)
			if p.fileCalls != 2 {
				t.Fatal("restore did not close its read and barrier owners once")
			}
		})
	}
}

func TestConstructorRejectsEveryLostFileCloseReceipt(t *testing.T) {
	for _, create := range []bool{false, true} {
		last := 3
		if create {
			last = 4
		}
		for fault := 0; fault <= last; fault++ {
			t.Run(fmt.Sprintf("create=%t/close=%d", create, fault), func(t *testing.T) {
				root := privateAccessRoot(t)
				if !create {
					control, err := Create(root, testBinding, newClock())
					if err != nil {
						t.Fatal("valid create control failed")
					}
					if err := control.Close(); err != nil {
						t.Fatal("control close failed")
					}
				}
				p := newCloseProbe(t)
				cause := &lostCloseReceipt{"snapshot"}
				p.fileFaultAt, p.fileCause = fault, cause
				var opened *disk
				factory := func(root string) (*disk, error) {
					d, err := openDiskWithCleanup(root, p.hooks())
					opened = d
					return d, err
				}
				owner, err := openWithDisk(root, testBinding, newClock(), create, factory)
				if fault == 0 {
					if err != nil || owner == nil || p.fileCalls != last || ConstructorCleanup(err) != ConstructorCleanupUnreported {
						t.Fatal("valid constructor control failed")
					}
					if observed := status(t, owner); observed != (Status{}) {
						t.Fatal("control fabricated default authority")
					}
					if err := owner.Close(); err != nil {
						t.Fatal("valid owner close failed")
					}
				} else {
					if owner != nil {
						owner.Close()
						t.Fatal("lost file close receipt returned a usable owner")
					}
					if ConstructorCleanup(err) != ConstructorCleanupUnknown || !CleanupUnknown(err) || !errors.Is(err, cause) {
						t.Fatal("file close failure was not retained as unknown cleanup")
					}
					safeStoreError(t, err)
					// The first receipt of a create is that of the private file, before
					// the store has its name: nothing was published, and a create
					// goes through afterwards.
					if create && fault == 1 {
						if OutcomeUnknown(err) {
							t.Fatal("an unpublished store was reported as possibly published")
						}
						if _, statErr := os.Lstat(filepath.Join(root, stateName)); !errors.Is(statErr, os.ErrNotExist) {
							t.Fatal("a store took its name without a confirmed write")
						}
						assertConsumed(t, opened, p, 2)
						again, err := Create(root, testBinding, newClock())
						if err != nil {
							t.Fatal("create after a lost receipt failed")
						}
						if err := again.Close(); err != nil {
							t.Fatal("close after the second create failed")
						}
						return
					}
					unknownPublication := (!create && fault == 2) || (create && fault == 3)
					if OutcomeUnknown(err) != unknownPublication {
						t.Fatal("cleanup uncertainty changed publication semantics")
					}
					wantCalls := fault
					if fault == last-1 {
						wantCalls = last
					}
					if p.fileCalls != wantCalls {
						t.Fatal("late barrier owner was not closed after nested read failure")
					}
				}
				assertConsumed(t, opened, p, 2)
				raw, readErr := os.ReadFile(filepath.Join(root, stateName))
				state, decodeErr := decodeState(testBinding, raw)
				if readErr != nil || decodeErr != nil || state.Revision != 0 || state.Generation != 0 || state.Approval != nil || len(state.Participants) != 0 {
					t.Fatal("constructor failure changed canonical state or created approval")
				}
			})
		}
	}
}

func TestReadCloseFailureCannotReturnBytesOrDiscloseSnapshot(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			f := fixtureState(t)
			p := newCloseProbe(t)
			cause := &lostCloseReceipt{"read"}
			p.fileFaultAt, p.fileCause = 1, cause
			f.store.disk.cleanup = p.hooks()
			var err error
			if direct {
				var raw []byte
				raw, err = f.store.disk.read()
				if raw != nil {
					t.Fatal("uncertain read returned bytes")
				}
			} else {
				var value Status
				value, err = f.store.Status(context.Background())
				if value != (Status{}) || !f.store.poisoned {
					t.Fatal("uncertain read returned a live status")
				}
			}
			if !CleanupUnknown(err) || OutcomeUnknown(err) || !errors.Is(err, cause) {
				t.Fatal("lost read close receipt was hidden")
			}
			safeStoreError(t, err)
			visits := 0
			if err := f.store.WithSnapshot(context.Background(), "main", func(port.AccessSnapshot) error { visits++; return nil }); err == nil || visits != 0 || p.fileCalls != 1 {
				t.Fatal("owner reused/disclosed state after uncertain read cleanup")
			}
			first := f.store.Close()
			if !CleanupUnknown(first) || !errors.Is(first, cause) || f.store.Close() != first {
				t.Fatal("later Close erased read cleanup uncertainty")
			}
			safeStoreError(t, first)
			assertConsumed(t, f.store.disk, p, 2)
		})
	}
}

func TestCloseLostReceiptIsStickyAndDoesNotRecloseReusedFD(t *testing.T) {
	f := fixtureState(t)
	p := newCloseProbe(t)
	lock, dir := f.store.disk.lock, f.store.disk.dir
	lockCause, dirCause := &lostCloseReceipt{"lock"}, &lostCloseReceipt{"directory"}
	p.fdCauses = []error{lockCause, dirCause}
	var borrowed *os.File
	p.afterFD = func(int) {
		if borrowed == nil {
			var err error
			borrowed, err = os.CreateTemp(f.home, "borrowed-after-close-")
			if err != nil {
				t.Fatal("borrowed handle setup failed")
			}
		}
	}
	f.store.disk.cleanup = p.hooks()
	first := f.store.Close()
	if !CleanupUnknown(first) || OutcomeUnknown(first) || !errors.Is(first, lockCause) || !errors.Is(first, dirCause) {
		t.Fatal("Close discarded an original owned-handle receipt")
	}
	safeStoreError(t, first)
	if len(p.fds) != 2 || p.fds[0] != lock || p.fds[1] != dir {
		t.Fatal("Close touched a different handle or skipped a remaining owner")
	}
	for range 3 {
		if f.store.Close() != first {
			t.Fatal("repeated Close falsely claimed success")
		}
	}
	assertConsumed(t, f.store.disk, p, 2)
	if _, err := borrowed.Write([]byte("foreign owner remains live")); err != nil {
		t.Fatal("repeated Close touched the new owner")
	}
	if err := borrowed.Close(); err != nil {
		t.Fatal("borrowed owner cleanup failed")
	}
}

func TestDecodeRefusalPreservesPrimaryBeforeConstructorCleanup(t *testing.T) {
	for _, raw := range []string{"{invalid", `{"schema":"invalid"}`} {
		f := fixtureState(t)
		if err := f.store.Close(); err != nil {
			t.Fatal("control close failed")
		}
		if err := os.WriteFile(filepath.Join(f.root, stateName), []byte(raw), 0600); err != nil {
			t.Fatal("corruption fixture failed")
		}
		p := newCloseProbe(t)
		cause := &lostCloseReceipt{"directory"}
		p.fdCauses = []error{nil, cause}
		factory := func(root string) (*disk, error) { return openDiskWithCleanup(root, p.hooks()) }
		owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
		if owner != nil {
			owner.Close()
			t.Fatal("invalid schema returned authority")
		}
		var syntax *json.SyntaxError
		var typed *json.UnmarshalTypeError
		if (!errors.As(err, &syntax) && !errors.As(err, &typed)) || !errors.Is(err, cause) || ConstructorCleanup(err) != ConstructorCleanupUnknown {
			t.Fatal("decode failure or cleanup cause disappeared")
		}
		safeStoreError(t, err)
	}
}

func TestPublicationRetainsCausesWithoutConflatingCleanup(t *testing.T) {
	for _, attempted := range []bool{false, true} {
		f := fixtureState(t)
		before, err := os.ReadFile(filepath.Join(f.root, stateName))
		if err != nil {
			t.Fatal("control read failed")
		}
		next := f.store.current
		next.Revision++
		cause := &os.PathError{Op: "guard", Path: "private symbolic native diagnostic", Err: unix.EIO}
		err = f.store.commitWithPublication(context.Background(), next, func(publish func() error) error {
			if attempted {
				if err := publish(); err != nil {
					return err
				}
			}
			return cause
		})
		if !errors.Is(err, cause) || OutcomeUnknown(err) != attempted || CleanupUnknown(err) || f.store.poisoned != attempted {
			t.Fatal("guard cause or original publication classification was lost")
		}
		safeStoreError(t, err)
		after, readErr := os.ReadFile(filepath.Join(f.root, stateName))
		if readErr != nil || bytes.Equal(before, after) == attempted {
			t.Fatal("publication/refusal changed visible bytes incorrectly")
		}
	}
}

func TestPublicationFileCloseFailuresKeepOriginalBytesAndUnknownFence(t *testing.T) {
	for _, fault := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(fault), func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			before, err := os.ReadFile(filepath.Join(f.root, stateName))
			if err != nil {
				t.Fatal("control read failed")
			}
			p := newCloseProbe(t)
			cause := &lostCloseReceipt{"publication file"}
			p.fileFaultAt, p.fileCause = fault, cause
			f.store.disk.cleanup = p.hooks()
			err = f.store.RevokeApproval(context.Background(), 1)
			if !CleanupUnknown(err) || !errors.Is(err, cause) || OutcomeUnknown(err) != (fault == 4) || !f.store.poisoned {
				t.Fatal("publication file-close failure was silently accepted or misclassified")
			}
			safeStoreError(t, err)
			after, readErr := os.ReadFile(filepath.Join(f.root, stateName))
			if readErr != nil || bytes.Equal(before, after) != (fault < 4) {
				t.Fatal("pre/post publication failure violated byte guarantees")
			}
			if closed := f.store.Close(); !errors.Is(closed, cause) || closed != f.store.Close() {
				t.Fatal("Close lost publication cleanup uncertainty")
			}
			assertConsumed(t, f.store.disk, p, 2)
			entries, err := os.ReadDir(f.root)
			if err != nil || len(entries) != 2 {
				t.Fatal("publication leaked disposable temporary state")
			}
		})
	}
}

func TestClosedInspectionRetainsCancellationCallbackAndLateCleanup(t *testing.T) {
	for _, kind := range []string{"late-close", "callback", "cancelled", "callback-and-cancelled", "first-read-close", "last-read-close"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			if err := f.store.Close(); err != nil {
				t.Fatal("control close failed")
			}
			raw, err := os.ReadFile(filepath.Join(f.root, stateName))
			if err != nil {
				t.Fatal("control read failed")
			}
			p := newCloseProbe(t)
			lockCause, dirCause := &lostCloseReceipt{"lock"}, &lostCloseReceipt{"directory"}
			p.fdCauses = []error{lockCause, dirCause}
			fileCause := &lostCloseReceipt{"inspection read"}
			if kind == "first-read-close" {
				p.fileFaultAt, p.fileCause = 1, fileCause
			}
			if kind == "last-read-close" {
				p.fileFaultAt, p.fileCause = 3, fileCause
			}
			callback := &os.PathError{Op: "visit", Path: "private symbolic native diagnostic", Err: unix.EIO}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			visits := 0
			err = withClosedInspection(ctx, f.root, testBinding, digest(raw), func(ClosedInspection) error {
				visits++
				if strings.Contains(kind, "cancelled") {
					cancel()
				}
				if strings.Contains(kind, "callback") {
					return callback
				}
				return nil
			}, p.hooks())
			if !CleanupUnknown(err) || OutcomeUnknown(err) || ConstructorCleanup(err) != ConstructorCleanupUnreported || len(p.fds) != 2 || !errors.Is(err, lockCause) || !errors.Is(err, dirCause) {
				t.Fatal("inspection cleanup hid or fabricated a scoped constructor receipt")
			}
			safeStoreError(t, err)
			if strings.Contains(kind, "callback") && !errors.Is(err, callback) {
				t.Fatal("cleanup erased callback refusal")
			}
			if strings.Contains(kind, "cancelled") && !errors.Is(err, context.Canceled) {
				t.Fatal("cleanup erased cancellation")
			}
			if p.fileFaultAt > 0 && !errors.Is(err, fileCause) {
				t.Fatal("inspection file close cause lost")
			}
			wantVisits := 1
			if kind == "first-read-close" {
				wantVisits = 0
			}
			if visits != wantVisits {
				t.Fatal("inspection visited after failed read or skipped the valid control")
			}
			after, readErr := os.ReadFile(filepath.Join(f.root, stateName))
			if readErr != nil || !bytes.Equal(raw, after) {
				t.Fatal("failed inspection changed retained bytes")
			}
		})
	}
}

func TestLateTemporaryCleanupFailureCannotMasqueradeAsKnownRefusal(t *testing.T) {
	f := fixtureState(t)
	next := f.store.current
	next.Revision++
	cause := errors.New("symbolic current-consent refusal")
	err := f.store.commitWithPublication(context.Background(), next, func(func() error) error {
		entries, err := os.ReadDir(f.root)
		if err != nil {
			t.Fatal("disposable temporary inventory unavailable")
		}
		found := 0
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".computer-access-") && strings.HasSuffix(entry.Name(), ".tmp") {
				found++
				// Replace only this call's disposable temporary entry with a test
				// directory. The adapter's ordinary unlink must now fail safely;
				// the temp fixture owns its eventual directory cleanup.
				path := filepath.Join(f.root, entry.Name())
				if err := os.Remove(path); err != nil {
					t.Fatal("temporary fixture removal failed")
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal("temporary fixture directory failed")
				}
			}
		}
		if found != 1 {
			t.Fatal("expected one exact call-owned temporary entry")
		}
		return cause
	})
	if !f.store.poisoned || !errors.Is(err, cause) || (!errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EISDIR)) || OutcomeUnknown(err) || CleanupUnknown(err) {
		t.Fatal("late entry cleanup failure hid its cause or left a usable owner")
	}
	safeStoreError(t, err)
}

func TestStoreWrappersAreClassifiedRefusals(t *testing.T) {
	cause := errors.New("unclassified native cause")
	for name, err := range map[string]error{
		"constructor":  &constructorFailure{cause: cause},
		"cleanup":      &cleanupFailure{cause: cause},
		"store":        &storeFailure{cause: cause},
		"store refuse": refuse(cause),
	} {
		if got := kernel.Of(fmt.Errorf("wrapped: %w", err)); got != kernel.Refused {
			t.Fatalf("%s classified %v, want Refused", name, got)
		}
	}
	for name, got := range map[string]kernel.Kind{
		"constructor": (*constructorFailure)(nil).Kind(),
		"cleanup":     (*cleanupFailure)(nil).Kind(),
		"store":       (*storeFailure)(nil).Kind(),
	} {
		if got != kernel.Unknown {
			t.Fatalf("nil %s classified %v, want Unknown", name, got)
		}
	}
}
