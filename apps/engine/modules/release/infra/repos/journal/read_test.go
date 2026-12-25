package journal

import (
	"bytes"
	"context"
	"errors"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeReadRejectsUnsafeRecords(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "directory", "fifo", "mode", "setuid", "oversized", "corrupt", "crossed", "unicode"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			name := filepath.Join(f.path, filename)
			switch kind {
			case "symlink":
				if err := os.WriteFile(filepath.Join(f.path, "other"), f.encoded(t, "prepared"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("other", name); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				f.put(t, "prepared")
				if err := os.Link(name, filepath.Join(f.path, "alias")); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(name, 0o700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := unix.Mkfifo(name, 0o600); err != nil {
					t.Fatal(err)
				}
			case "mode":
				f.put(t, "prepared")
				if err := os.Chmod(name, 0o640); err != nil {
					t.Fatal(err)
				}
			case "setuid":
				f.put(t, "prepared")
				if err := os.Chmod(name, 0o600|os.ModeSetuid); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				if err := os.WriteFile(name, bytes.Repeat([]byte(" "), codec.MaxRecordBytes+1), 0o600); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(name, []byte("private invalid fixture"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "crossed":
				data := bytes.ReplaceAll(f.encoded(t, "prepared"), []byte(f.operation.Target.Digest), []byte(strings.Repeat("f", 64)))
				if err := os.WriteFile(name, data, 0o600); err != nil {
					t.Fatal(err)
				}
			case "unicode":
				if err := os.WriteFile(name, []byte("{\"schema\":\"\\ud800\"}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			view, err := r.Read(context.Background())
			if view != nil || err == nil {
				t.Fatalf("unsafe %s admitted", kind)
			}
			if strings.Contains(err.Error(), f.path) || strings.Contains(err.Error(), "private invalid") {
				t.Fatal("private bytes leaked")
			}
			if kind == "crossed" && !errors.Is(err, codec.BindingMismatch) {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeReadBoundsAndSnapshotRaces(t *testing.T) {
	f := newFixture(t)
	r := f.open(t)
	data := f.encoded(t, "prepared")
	data = append(data, bytes.Repeat([]byte(" "), codec.MaxRecordBytes-len(data))...)
	if err := os.WriteFile(filepath.Join(f.path, filename), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if mustRead(t, r).Value == nil {
		t.Fatal("exact bound refused")
	}
	for _, kind := range []string{"replace-before-open", "fifo-before-open", "symlink-before-open", "replace-after-read", "in-place", "grow", "hardlink", "disappear"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			f.put(t, "prepared")
			name := filepath.Join(f.path, filename)
			r.step = func(at string) error {
				point := "read-bytes"
				if strings.HasSuffix(kind, "before-open") {
					point = "read-open"
				}
				if at != point {
					return nil
				}
				switch kind {
				case "replace-before-open", "replace-after-read":
					if err := os.Rename(name, name+".old"); err != nil {
						t.Fatal(err)
					}
					f.put(t, "prepared")
				case "fifo-before-open":
					if err := os.Remove(name); err != nil {
						t.Fatal(err)
					}
					if err := unix.Mkfifo(name, 0o600); err != nil {
						t.Fatal(err)
					}
				case "symlink-before-open":
					if err := os.Rename(name, name+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(filename+".old", name); err != nil {
						t.Fatal(err)
					}
				case "in-place":
					f.put(t, "verified")
				case "grow":
					fd, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := fd.Write([]byte(" ")); err != nil {
						t.Fatal(err)
					}
					fd.Close()
				case "hardlink":
					if err := os.Link(name, name+".alias"); err != nil {
						t.Fatal(err)
					}
				case "disappear":
					if err := os.Remove(name); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			view, err := r.Read(context.Background())
			if view != nil {
				t.Fatal("changing read admitted")
			}
			requireError(t, err, release.JournalChanged)
		})
	}
}

func TestAbsenceAndParentReplacementAreNotEmptyState(t *testing.T) {
	for _, kind := range []string{"absence-race", "parent-replace", "parent-mode", "ancestor-symlink"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			switch kind {
			case "absence-race":
				r.step = func(at string) error {
					if at == "read-absence" {
						f.put(t, "prepared")
					}
					return nil
				}
			case "parent-replace":
				if err := os.Rename(f.path, f.path+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(f.path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "parent-mode":
				if err := os.Chmod(f.path, 0o750); err != nil {
					t.Fatal(err)
				}
			case "ancestor-symlink":
				parent := filepath.Dir(f.path)
				moved := parent + "-moved"
				if err := os.Rename(parent, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(moved, parent); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Remove(parent); os.Rename(moved, parent) })
			}
			view, err := r.Read(context.Background())
			if view != nil {
				t.Fatal("uncertain root became absence")
			}
			requireError(t, err, release.JournalChanged)
		})
	}
}

func TestNativeOwnerMeasurementAndForeignOwnerLimit(t *testing.T) {
	f := newFixture(t)
	f.put(t, "prepared")
	info, err := os.Lstat(filepath.Join(f.path, filename))
	if err != nil {
		t.Fatal(err)
	}
	actual, ok := metadata(info)
	if !ok || actual.UID != uint64(os.Geteuid()) || !privateFile(info, actual) {
		t.Fatal("actual owned file not qualified")
	}
	synthetic := actual
	synthetic.UID++
	if privateFile(info, synthetic) {
		t.Fatal("predicate-only foreign owner accepted")
	}
	t.Run("actual-foreign-owner", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("changing disposable file UID requires root; no escalation or foreign-UID native claim")
		}
		if err := os.Chown(filepath.Join(f.path, filename), 1, -1); err != nil {
			t.Fatal(err)
		}
		r := f.open(t)
		view, err := r.Read(context.Background())
		if view != nil || err == nil {
			t.Fatal("foreign owner accepted")
		}
	})
}

func TestAncestorGenerationCannotBeReboundAroundSameOperation(t *testing.T) {
	f := newFixture(t)
	r := f.open(t)
	parent := filepath.Dir(f.path)
	moved := parent + "-old"
	if err := os.Rename(parent, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(moved, f.operation.ID), f.path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Rename(f.path, filepath.Join(moved, f.operation.ID))
		os.Remove(parent)
		os.Rename(moved, parent)
	})
	value, err := r.Read(context.Background())
	if value != nil {
		t.Fatal("same operation inode rebound to a new parent generation")
	}
	requireError(t, err, release.JournalChanged)
}

// These tests use actual disposable filesystem objects with symbolic admission.
// They establish no live helper, installed profile, package or startup authority.
func helperContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestNativeHelperReadExactByteBoundaryAndGenericCompatibility(t *testing.T) {
	for _, size := range []int{8192, 8193, codec.MaxRecordBytes} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			data := f.encoded(t, "prepared")
			data = append(data, bytes.Repeat([]byte(" \n\t"), (size-len(data))/3)...)
			data = append(data, bytes.Repeat([]byte(" "), size-len(data))...)
			if len(data) != size {
				t.Fatal("incorrect physical fixture size")
			}
			if err := os.WriteFile(filepath.Join(f.path, filename), data, 0o600); err != nil {
				t.Fatal(err)
			}
			generic := mustRead(t, r)
			view, err := r.ReadHelper(helperContext(t))
			if size == 8192 {
				if err != nil || !reflect.DeepEqual(view, generic) {
					t.Fatalf("exact helper bound refused or changed view: %v", err)
				}
			} else {
				if view != nil {
					t.Fatal("oversized helper view admitted")
				}
				requireError(t, err, codec.Oversized)
			}
			if !reflect.DeepEqual(mustRead(t, r), generic) {
				t.Fatal("helper read changed generic revision")
			}
		})
	}
}

func TestNativeHelperReadRejectsUnsafeAndUnboundRecords(t *testing.T) {
	for _, kind := range []string{"malformed", "repeated", "repeated-inside", "noted", "crossed", "oversized-malformed", "symlink", "hardlink", "directory", "fifo", "mode", "setuid"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			name := filepath.Join(f.path, filename)
			want := error(codec.Invalid)
			switch kind {
			case "malformed":
				if err := os.WriteFile(name, []byte("private invalid input"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "repeated", "repeated-inside", "noted":
				edit := map[string][2]string{
					"repeated":        {`"phase":`, `"phase":"completed","phase":`},
					"repeated-inside": {`"version":`, `"version":"0","version":`},
					"noted":           {`"phase":`, `"note":"predecessor_drain_unconfirmed","phase":`},
				}[kind]
				data := bytes.Replace(f.encoded(t, "prepared"), []byte(edit[0]), []byte(edit[1]), 1)
				if err := os.WriteFile(name, data, 0o600); err != nil {
					t.Fatal(err)
				}
			case "crossed":
				data := bytes.ReplaceAll(f.encoded(t, "prepared"), []byte(f.operation.Target.Digest), []byte(strings.Repeat("f", 64)))
				if err := os.WriteFile(name, data, 0o600); err != nil {
					t.Fatal(err)
				}
				want = codec.BindingMismatch
			case "oversized-malformed":
				if err := os.WriteFile(name, bytes.Repeat([]byte("!"), 8193), 0o600); err != nil {
					t.Fatal(err)
				}
				want = codec.Oversized
			case "symlink":
				if err := os.WriteFile(filepath.Join(f.path, "other"), f.encoded(t, "prepared"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("other", name); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				f.put(t, "prepared")
				if err := os.Link(name, name+".alias"); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(name, 0o700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := unix.Mkfifo(name, 0o600); err != nil {
					t.Fatal(err)
				}
			case "mode":
				f.put(t, "prepared")
				if err := os.Chmod(name, 0o640); err != nil {
					t.Fatal(err)
				}
			case "setuid":
				f.put(t, "prepared")
				if err := os.Chmod(name, 0o600|os.ModeSetuid); err != nil {
					t.Fatal(err)
				}
			}
			view, err := r.ReadHelper(helperContext(t))
			if view != nil {
				t.Fatal("unsafe helper view admitted")
			}
			requireError(t, err, want)
			if strings.Contains(err.Error(), f.path) || strings.Contains(err.Error(), "private invalid") {
				t.Fatal("private bytes leaked")
			}
		})
	}
}

func helperFileState(t *testing.T, name string) fileState {
	t.Helper()
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	state, ok := metadata(info)
	if !ok {
		t.Fatal("native metadata unavailable")
	}
	return state
}

func TestNativeHelperReadPreservesBytesMetadataAndAbsence(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "present"}[present], func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			name := filepath.Join(f.path, filename)
			var before fileState
			if present {
				f.put(t, "launch_requested")
				before = helperFileState(t, name)
			}
			directory := helperFileState(t, f.path)
			ancestor := helperFileState(t, filepath.Dir(f.path))
			entries, err := os.ReadDir(f.path)
			if err != nil {
				t.Fatal(err)
			}
			view, err := r.ReadHelper(helperContext(t))
			if err != nil || view == nil || (view.Value != nil) != present {
				t.Fatalf("read: %+v %v", view, err)
			}
			if present {
				data, err := os.ReadFile(name)
				if err != nil || !bytes.Equal(data, f.encoded(t, "launch_requested")) || helperFileState(t, name) != before {
					t.Fatal("helper read changed bytes, identity, owner, mode, links, mtime or ctime")
				}
			} else if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("absent journal changed")
			}
			afterEntries, err := os.ReadDir(f.path)
			if err != nil || !reflect.DeepEqual(entries, afterEntries) || helperFileState(t, f.path) != directory || helperFileState(t, filepath.Dir(f.path)) != ancestor {
				t.Fatal("helper read changed directory metadata or entries")
			}
			if f.admission.verified != 1 || f.admission.retained != 0 || f.admission.unknown || r.unknown {
				t.Fatal("read invoked admission or changed uncertainty")
			}
		})
	}
}

type helperLaggingContext struct {
	context.Context
	until time.Time
	calls atomic.Int32
	once  chan struct{}
}

func (c *helperLaggingContext) Deadline() (time.Time, bool) {
	if c.calls.Add(1) == 1 && c.once != nil {
		close(c.once)
	}
	return c.until, true
}

func TestHelperReadRejectsInvalidAndCancelledContextBeforeQuery(t *testing.T) {
	cancelled, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Second))
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"nil", nil, release.JournalInvalid},
		{"missing-deadline", context.Background(), release.JournalInvalid},
		{"zero-deadline", &helperLaggingContext{Context: context.Background()}, release.JournalInvalid},
		{"cancelled", cancelled, context.Canceled},
		{"stale-deadline-delayed-err", &helperLaggingContext{Context: context.Background(), until: time.Now().Add(-time.Second)}, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			view, err := r.readHelper(tc.ctx, func(readOptions) (*observation, error) {
				t.Fatal("query issued with invalid context")
				return nil, nil
			})
			if view != nil {
				t.Fatal("invalid context returned view")
			}
			requireError(t, err, tc.want)
		})
	}
}

func TestHelperReadCapturesOriginalDeadlineBeforeGateWait(t *testing.T) {
	f := newFixture(t)
	r := f.open(t)
	ctx := &helperLaggingContext{Context: context.Background(), until: time.Now().Add(25 * time.Millisecond), once: make(chan struct{})}
	f.gate.Lock()
	result := make(chan error, 1)
	var queried atomic.Bool
	go func() {
		view, err := r.readHelper(ctx, func(readOptions) (*observation, error) {
			queried.Store(true)
			return nil, errors.New("query must not run after original deadline")
		})
		if view != nil {
			result <- errors.New("late gate acquisition returned success")
			return
		}
		result <- err
	}()
	<-ctx.once
	time.Sleep(time.Until(ctx.until) + time.Millisecond)
	f.gate.Unlock()
	requireError(t, <-result, context.DeadlineExceeded)
	if queried.Load() || ctx.calls.Load() != 1 || ctx.Err() != nil || ctx.Done() != nil {
		t.Fatal("deadline renewed or delayed-timer fixture invalid")
	}
}

func TestHelperReadRetainsGateAndQueryFailureThroughActualReturn(t *testing.T) {
	for _, kind := range []string{"cancel-success", "deadline-success", "cancel-opaque", "deadline-unknown"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			r := f.open(t)
			f.put(t, "prepared")
			ctx := helperContext(t)
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			var lag *helperLaggingContext
			if strings.HasPrefix(kind, "deadline") {
				lag = &helperLaggingContext{Context: context.Background(), until: time.Now().Add(250 * time.Millisecond)}
				ctx = lag
			}
			var queryErr error
			if kind == "cancel-opaque" {
				queryErr = errors.New("opaque query failure")
			} else if kind == "deadline-unknown" {
				queryErr = release.JournalUnknown
			}
			entered, drain := make(chan struct{}), make(chan struct{})
			result := make(chan error, 1)
			go func() {
				view, err := r.readHelper(ctx, func(options readOptions) (*observation, error) {
					observed, err := r.readWithOptions(options)
					if err != nil {
						return nil, err
					}
					close(entered)
					<-drain
					return observed, queryErr
				})
				if view != nil {
					result <- errors.New("late query success")
					return
				}
				result <- err
			}()
			select {
			case <-entered:
			case err := <-result:
				t.Fatalf("native query did not reach drain: %v", err)
			}
			if lag == nil {
				cancel()
			} else {
				time.Sleep(time.Until(lag.until) + time.Millisecond)
			}
			if f.gate.TryLock() {
				f.gate.Unlock()
				close(drain)
				t.Fatal("gate released before actual query return")
			}
			closing := make(chan error, 1)
			go func() { closing <- r.Close() }()
			select {
			case <-result:
				close(drain)
				t.Fatal("returned before query drain")
			case <-closing:
				close(drain)
				t.Fatal("Close bypassed query custody")
			default:
			}
			close(drain)
			err := <-result
			requireError(t, err, release.JournalCancelled)
			want := context.Canceled
			if lag != nil {
				want = context.DeadlineExceeded
				if lag.calls.Load() != 1 || lag.Err() != nil {
					t.Fatal("original deadline not retained independently")
				}
			}
			requireError(t, err, want)
			if queryErr != nil {
				requireError(t, err, queryErr)
			}
			if err := <-closing; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeHelperReadCancellationAtIOCheckpoints(t *testing.T) {
	for _, point := range []string{"read-absence", "read-open", "read-bytes"} {
		for _, kind := range []string{"cancel", "deadline", "cancel-failure", "deadline-failure"} {
			t.Run(point+"-"+kind, func(t *testing.T) {
				f := newFixture(t)
				r := f.open(t)
				if point != "read-absence" {
					f.put(t, "prepared")
				}
				ctx, cancel := context.WithCancel(helperContext(t))
				defer cancel()
				stop := cancel
				want := context.Canceled
				if strings.HasPrefix(kind, "deadline") {
					lag := &helperLaggingContext{Context: context.Background(), until: time.Now().Add(100 * time.Millisecond)}
					ctx = lag
					stop = func() { time.Sleep(time.Until(lag.until) + time.Millisecond) }
					want = context.DeadlineExceeded
				}
				failure := strings.HasSuffix(kind, "failure")
				r.step = func(at string) error {
					if at == point {
						stop()
						if failure {
							return errors.New("synthetic snapshot race")
						}
					}
					return nil
				}
				view, err := r.ReadHelper(ctx)
				if view != nil {
					t.Fatal("cancelled IO returned late success")
				}
				requireError(t, err, release.JournalCancelled)
				requireError(t, err, want)
				if failure {
					requireError(t, err, release.JournalChanged)
				}
			})
		}
	}
}

func TestHelperReadPreservesQueryFailureWithoutReclassification(t *testing.T) {
	for _, cause := range []error{errors.New("opaque query failure"), release.JournalUnknown} {
		f := newFixture(t)
		r := f.open(t)
		view, err := r.readHelper(helperContext(t), func(readOptions) (*observation, error) {
			return nil, cause
		})
		if view != nil || err != cause {
			t.Fatalf("query failure reclassified: %v", err)
		}
	}
}

func TestNativeHelperReadDoesNotClearOriginalUnknown(t *testing.T) {
	f := newFixture(t)
	first, alias := f.open(t), f.open(t)
	before := mustRead(t, first)
	first.step = func(at string) error {
		if at == "ack-before" {
			return errors.New("synthetic lost acknowledgement")
		}
		return nil
	}
	_, err := first.CompareAndSwap(context.Background(), before.Revision, f.value("launch_requested"))
	requireError(t, err, release.JournalUnknown)
	calls, retained := f.admission.verified, f.admission.retained
	for _, r := range []*Repo{first, alias} {
		view, err := r.ReadHelper(helperContext(t))
		if err != nil || view == nil || view.Value == nil || view.Value.Phase != "launch_requested" {
			t.Fatalf("physical uncertain intent missing: %v", err)
		}
		if release.Assess(release.Observation{Operation: f.operation, Journal: view.Value}).Kind != release.Unresolved {
			t.Fatal("readback supplied effect or startup acceptance")
		}
		_, err = r.CompareAndSwap(context.Background(), view.Revision, f.value("prepared"))
		requireError(t, err, release.JournalUnknown)
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if !first.unknown || !f.admission.unknown || f.admission.verified != calls || f.admission.retained != retained {
		t.Fatal("helper read or Close changed original unknown retention")
	}
}

// Preserve the generic reader's existing metadata rejection above its own
// physical limit, including the shared CAS read path.
func TestGenericOversizedReadKeepsInvalidClassification(t *testing.T) {
	f := newFixture(t)
	r := f.open(t)
	f.put(t, "prepared")
	p := filepath.Join(f.path, filename)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, bytes.Repeat([]byte(" "), codec.MaxRecordBytes+1-len(data))...)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	view, err := r.Read(context.Background())
	if view != nil || !errors.Is(err, codec.Invalid) || errors.Is(err, codec.Oversized) {
		t.Fatalf("generic oversized classification changed: view=%v err=%v", view, err)
	}
	view, err = r.ReadHelper(helperContext(t))
	if view != nil || !errors.Is(err, codec.Invalid) {
		t.Fatalf("helper metadata limit changed: view=%v err=%v", view, err)
	}
	view, err = r.CompareAndSwap(context.Background(), strings.Repeat("a", 64), f.value("prepared"))
	if view != nil || !errors.Is(err, codec.Invalid) {
		t.Fatalf("CAS metadata limit changed: view=%v err=%v", view, err)
	}
}
