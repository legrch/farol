package rejection

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	"golang.org/x/sys/unix"
)

func TestConstructorAndRecordPhysicalPersistence(t *testing.T) {
	f := setup(t)
	before := nativeState(t, f.path)
	beforeParent := nativeState(t, filepath.Dir(f.path))
	names := entries(t, f.path)
	r := f.open(t)
	if nativeState(t, f.path) != before || nativeState(t, filepath.Dir(f.path)) != beforeParent || !reflect.DeepEqual(entries(t, f.path), names) {
		t.Fatal("constructor mutated namespace")
	}
	flags, err := unix.FcntlInt(f.file.Fd(), unix.F_GETFL, 0)
	must(t, err)
	failedBefore := nativeState(t, filepath.Join(f.path, failedName))
	must(t, r.Record(context.Background(), f.expected))
	afterFlags, err := unix.FcntlInt(f.file.Fd(), unix.F_GETFL, 0)
	must(t, err)
	if flags != afterFlags {
		t.Fatal("borrowed description reconfigured")
	}
	path := filepath.Join(f.path, filename)
	data, err := os.ReadFile(path)
	must(t, err)
	value, err := codec.DecodeRejectedTarget(data, record(f.owner.op, f.expected).Operation)
	must(t, err)
	want := record(f.owner.op, f.expected)
	if *value != want || len(data) > 8192 || !nativeState(t, path).file() || nativeState(t, filepath.Join(f.path, failedName)) != failedBefore {
		t.Fatal("physical binding or metadata changed")
	}
	if len(entries(t, f.path)) != 2 || f.owner.unknown {
		t.Fatal("unexpected temp or unknown")
	}
	copy := *r
	classified(t, copy.Record(context.Background(), f.expected), "attempt_used", false, false)
	must(t, r.Close())
	if _, err := f.file.Stat(); err != nil {
		t.Fatal("borrowed descriptor closed")
	}
	// A separate adapter must refuse this existing record even if bytes match.
	again := f.open(t)
	classified(t, again.Record(context.Background(), f.expected), "existing", false, false)
	data2, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(data, data2) {
		t.Fatal("existing record replaced")
	}
}

func TestAttemptConsumedBeforeCancellationAndInput(t *testing.T) {
	for _, kind := range []string{"nil", "canceled", "identity", "overflow", "leading-zero"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			r := f.open(t)
			copy := *r
			ctx := context.Background()
			id := f.expected
			switch kind {
			case "nil":
				ctx = nil
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "identity":
				id.Inode = "0"
			case "overflow":
				id.Device = "18446744073709551616"
			case "leading-zero":
				id.Inode = "0" + id.Inode
			}
			classified(t, r.Record(ctx, id), "", false, false)
			classified(t, copy.Record(context.Background(), f.expected), "attempt_used", false, false)
			if len(entries(t, f.path)) != 1 || f.owner.unknown {
				t.Fatal("pre-effect failure mutated")
			}
		})
	}
}

func TestPreexistingRecordNeverAdoptedOrRead(t *testing.T) {
	for _, kind := range []string{"matching", "malformed", "oversized", "symlink", "hardlink", "fifo", "directory", "unsafe-mode"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			r := f.open(t)
			path := filepath.Join(f.path, filename)
			data, err := codec.EncodeRejectedTarget(record(f.owner.op, f.expected))
			must(t, err)
			switch kind {
			case "malformed":
				data = []byte("private malformed data")
			case "oversized":
				data = bytes.Repeat([]byte("x"), 8193)
			}
			switch kind {
			case "symlink":
				must(t, os.Symlink(failedName, path))
			case "directory":
				must(t, os.Mkdir(path, 0o700))
			case "fifo":
				must(t, unix.Mkfifo(path, 0o600))
			default:
				must(t, os.WriteFile(path, data, 0o600))
			}
			if kind == "hardlink" {
				must(t, os.Link(path, path+".alias"))
			}
			if kind == "unsafe-mode" {
				must(t, os.Chmod(path, 0o666))
			}
			before := nativeState(t, path)
			names := entries(t, f.path)
			classified(t, r.Record(context.Background(), f.expected), "existing", false, false)
			if nativeState(t, path) != before || !reflect.DeepEqual(entries(t, f.path), names) || f.owner.unknown {
				t.Fatal("existing evidence changed")
			}
			if before.mode&unix.S_IFMT == unix.S_IFREG {
				after, err := os.ReadFile(path)
				must(t, err)
				if !bytes.Equal(after, data) {
					t.Fatal("bytes replaced")
				}
			}
		})
	}
}

func TestFailedDirectoryAndParentReplacement(t *testing.T) {
	for _, kind := range []string{"symlink", "file", "fifo", "mode", "setuid", "replace", "parent-replace", "operation-replace", "parent-mode", "failed-content"} {
		for _, point := range []string{"create-before", "publish-before"} {
			t.Run(kind+"-"+point, func(t *testing.T) {
				f := setup(t)
				r := f.open(t)
				r.state.step = func(at string) error {
					if at != point {
						return nil
					}
					path := filepath.Join(f.path, failedName)
					switch kind {
					case "symlink", "file", "fifo", "replace":
						must(t, os.Rename(path, path+"-old"))
						switch kind {
						case "symlink":
							must(t, os.Symlink(failedName+"-old", path))
						case "file":
							must(t, os.WriteFile(path, []byte("x"), 0o600))
						case "fifo":
							must(t, unix.Mkfifo(path, 0o600))
						case "replace":
							must(t, os.Mkdir(path, 0o755))
						}
					case "mode":
						must(t, os.Chmod(path, 0o777))
					case "setuid":
						must(t, os.Chmod(path, 0o755|os.ModeSetuid))
					case "failed-content":
						must(t, os.WriteFile(filepath.Join(path, "another"), []byte("x"), 0o600))
					case "parent-mode":
						must(t, os.Chmod(filepath.Dir(f.path), 0o755))
					case "operation-replace":
						must(t, os.Rename(f.path, f.path+"-old"))
						must(t, os.Mkdir(f.path, 0o700))
					case "parent-replace":
						parent := filepath.Dir(f.path)
						must(t, os.Rename(parent, parent+"-old"))
						must(t, os.Mkdir(parent, 0o700))
						must(t, os.Rename(filepath.Join(parent+"-old", f.owner.op.ID), f.path))
						t.Cleanup(func() { must(t, os.RemoveAll(parent+"-old")) })
					}
					return nil
				}
				err := r.Record(context.Background(), f.expected)
				classified(t, err, "", false, point == "publish-before")
				if f.owner.unknown != (point == "publish-before") {
					t.Fatal("owner retention mismatch")
				}
				if _, err := os.Lstat(filepath.Join(f.path, filename)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unsafe effect published")
				}
			})
		}
	}
}

func TestNativeNoReplaceCollisionAndQuarantine(t *testing.T) {
	f := setup(t)
	r := f.open(t)
	other := []byte("other writer evidence")
	r.state.publish = func(fd int, temp string) error {
		must(t, os.WriteFile(filepath.Join(f.path, filename), other, 0o600))
		return publish(fd, temp)
	}
	err := r.Record(context.Background(), f.expected)
	classified(t, err, "native", true, true)
	if !errors.Is(err, unix.EEXIST) || !f.owner.unknown {
		t.Fatal("collision cause lost")
	}
	data, err := os.ReadFile(filepath.Join(f.path, filename))
	must(t, err)
	if !bytes.Equal(data, other) || len(entries(t, f.path)) != 3 {
		t.Fatal("collision replaced or deleted evidence")
	}
}

func TestNativeFailuresRetainExactCausesAndNeverReplay(t *testing.T) {
	for _, point := range []string{"create-after", "write-before", "write-after", "file-sync-before", "file-sync-after", "file-close-after", "publish-before", "rename-after", "parent-sync-before", "parent-sync-after", "readback-before", "read-open", "read-bytes", "ack-before"} {
		t.Run(point, func(t *testing.T) {
			f := setup(t)
			r := f.open(t)
			copy := *r
			sentinel := fmt.Errorf("injected %s: %w", point, unix.EIO)
			r.state.step = func(at string) error {
				if at == point {
					return sentinel
				}
				return nil
			}
			err := r.Record(context.Background(), f.expected)
			classified(t, err, "native", true, true)
			if !errors.Is(err, sentinel) || !errors.Is(err, unix.EIO) || !f.owner.unknown {
				t.Fatal("original cause or retention lost")
			}
			names := entries(t, f.path)
			if len(names) != 2 {
				t.Fatal("uncertain evidence not quarantined")
			}
			classified(t, copy.Record(context.Background(), f.expected), "attempt_used", false, true)
			calls := f.owner.calls
			must(t, r.Close())
			again, err := New(f.ctx, f.file, f.owner.binding, f.owner.op, f.owner, f.until)
			if again != nil {
				t.Fatal("new adapter cleared uncertainty")
			}
			classified(t, err, "unknown", false, true)
			if f.owner.calls != calls || !reflect.DeepEqual(entries(t, f.path), names) {
				t.Fatal("new adapter replayed or cleaned up")
			}
		})
	}
}

func TestActualNativeAndPartialWriteFailures(t *testing.T) {
	for _, kind := range []string{"partial-enospc", "short-write", "file-sync", "parent-sync", "owned-close", "lost-create"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			r := f.open(t)
			cause := error(unix.EIO)
			switch kind {
			case "partial-enospc":
				cause = unix.ENOSPC
				r.state.write = func(file *os.File, data []byte) (int, error) {
					n, err := file.Write(data[:3])
					must(t, err)
					return n, unix.ENOSPC
				}
			case "short-write":
				cause = io.ErrShortWrite
				r.state.write = func(*os.File, []byte) (int, error) { return 0, nil }
			case "file-sync", "parent-sync":
				r.state.sync = func(file *os.File) error {
					if (file == f.file) == (kind == "parent-sync") {
						return unix.Fsync(-1)
					}
					return file.Sync()
				}
				cause = unix.EBADF
			case "owned-close":
				r.state.close = func(file *os.File) error {
					err := file.Close()
					if file.Name() == "rejection-temp" {
						must(t, err)
						return unix.EIO
					}
					return err
				}
			case "lost-create":
				r.state.create = func(fd int, name string, flags int, mode uint32) (int, error) {
					opened, err := unix.Openat(fd, name, flags, mode)
					must(t, err)
					return opened, unix.EIO
				}
			}
			err := r.Record(context.Background(), f.expected)
			classified(t, err, "", true, true)
			if !errors.Is(err, cause) || !f.owner.unknown || len(entries(t, f.path)) != 2 {
				t.Fatal("native cause/evidence lost")
			}
		})
	}
}

func TestReadbackRejectsReplacedUnsafeAndDuplicateBytes(t *testing.T) {
	for _, kind := range []string{"replacement", "symlink", "hardlink", "mode", "setuid", "duplicate", "unicode", "oversized", "mutation-during-read"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			r := f.open(t)
			path := filepath.Join(f.path, filename)
			r.state.step = func(at string) error {
				point := "readback-before"
				if kind == "mutation-during-read" {
					point = "read-bytes"
				}
				if at != point {
					return nil
				}
				switch kind {
				case "replacement":
					must(t, os.Rename(path, path+"-old"))
					must(t, os.WriteFile(path, []byte("different"), 0o600))
				case "symlink":
					must(t, os.Rename(path, path+"-old"))
					must(t, os.Symlink(filename+"-old", path))
				case "hardlink":
					must(t, os.Link(path, path+".alias"))
				case "mode":
					must(t, os.Chmod(path, 0o644))
				case "setuid":
					must(t, os.Chmod(path, 0o600|os.ModeSetuid))
				case "duplicate":
					data, err := os.ReadFile(path)
					must(t, err)
					data = bytes.Replace(data, []byte(`"device":`), []byte(`"device":"0","device":`), 1)
					must(t, os.WriteFile(path, data, 0o600))
				case "unicode":
					must(t, os.WriteFile(path, []byte(`{"version":"\ud800"}`), 0o600))
				case "oversized":
					must(t, os.WriteFile(path, bytes.Repeat([]byte("x"), 8193), 0o600))
				case "mutation-during-read":
					must(t, os.WriteFile(path, []byte("changed"), 0o600))
				}
				return nil
			}
			err := r.Record(context.Background(), f.expected)
			classified(t, err, "native", true, true)
			if !f.owner.unknown {
				t.Fatal("unsafe readback cleared uncertainty")
			}
		})
	}
}

// An unwind is no acknowledgement even when complete bytes are visible. The
// original gate and owner must survive both panic and Goexit after persistence.
func TestIncompleteRecordScopeRetainsOriginalOwner(t *testing.T) {
	for _, kind := range []string{"panic", "goexit"} {
		for _, point := range []string{"create-before", "create-after", "ack-before"} {
			t.Run(kind+"-"+point, func(t *testing.T) {
				f := setup(t)
				r := f.open(t)
				marker := new(int)
				r.state.step = func(at string) error {
					if at == point {
						if kind == "panic" {
							panic(marker)
						}
						runtime.Goexit()
					}
					return nil
				}
				done := make(chan struct{})
				observed := make(chan any, 1)
				go func() {
					defer close(done)
					defer func() {
						if v := recover(); v != nil {
							observed <- v
						}
					}()
					_ = r.Record(context.Background(), f.expected)
				}()
				<-done
				if kind == "panic" {
					select {
					case v := <-observed:
						if v != marker {
							t.Fatal("original panic replaced")
						}
					default:
						t.Fatal("panic swallowed")
					}
				}
				possible := point != "create-before"
				if f.owner.unknown != possible {
					t.Fatal("incomplete persistence scope did not retain original owner")
				}
				if !f.owner.gate.TryLock() {
					t.Fatal("gate not released after actual unwind")
				}
				f.owner.gate.Unlock()
				classified(t, r.Record(context.Background(), f.expected), "attempt_used", false, possible)
				if possible {
					again, err := New(f.ctx, f.file, f.owner.binding, f.owner.op, f.owner, f.until)
					if again != nil {
						t.Fatal("new adapter cleared incomplete persistence")
					}
					classified(t, err, "unknown", false, true)
				}
			})
		}
	}
}
