//go:build darwin || linux

package mutation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// Authored for Lead's reserved native lane. Disposable roots and synthetic
// canonical receipts only; no owner profile, app, process or provider evidence.
func settledNativeFixture(t *testing.T) (Root, SettledSelection, []ExpectedSettledRecord, []settledBytes) {
	t.Helper()
	selection, expected, entries := settledPureFixture(t)
	return settledNativeFixtureForRecords(t, selection, expected, entries)
}

func settledNativeFixtureForRecords(t *testing.T, selection SettledSelection, expected []ExpectedSettledRecord, entries []settledBytes) (Root, SettledSelection, []ExpectedSettledRecord, []settledBytes) {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(path, "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	// Fixture authors the EXISTING lock, not InspectSettled.
	if err := os.WriteFile(filepath.Join(path, writerName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	root := Root{Path: path, Device: uint64(s.Dev), Inode: s.Ino, OwnerUID: s.Uid}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(path, "mutations", e.key), e.raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root, selection, expected, entries
}

type settledNativeOriginal struct {
	stat unix.Stat_t
	raw  []byte
	link string
}

func settledNativeSnapshot(t *testing.T, root string) map[string]settledNativeOriginal {
	t.Helper()
	result := make(map[string]settledNativeOriginal)
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		var original settledNativeOriginal
		if err := unix.Lstat(path, &original.stat); err != nil {
			return err
		}
		switch uint32(original.stat.Mode) & unix.S_IFMT {
		case unix.S_IFREG:
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			original.raw = raw
		case unix.S_IFLNK:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			original.link = link
		}
		result[path] = original
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func settledNativePreserved(t *testing.T, root string, before map[string]settledNativeOriginal) {
	t.Helper()
	after := settledNativeSnapshot(t, root)
	if len(before) != len(after) {
		t.Fatal("inspection changed namespace")
	}
	for path, original := range before {
		current, ok := after[path]
		if !ok || !descriptor.Stable(original.stat, current.stat) || !bytes.Equal(original.raw, current.raw) || original.link != current.link {
			t.Fatal("inspection changed or replaced an original", filepath.Base(path))
		}
	}
}

func TestSettledInspectionNativeClosedSetAndHeldWriter(t *testing.T) {
	root, selection, expected, _ := settledNativeFixture(t)
	before := settledNativeSnapshot(t, root.Path)
	visits := 0
	out, err := InspectSettled(context.Background(), root, selection, expected, func(meta SettledInspection) error {
		visits++
		if meta.Root != root || meta.MutationsInode == 0 || meta.LockInode == 0 || meta.Retained[0].Key >= meta.Retained[1].Key {
			t.Fatal("invalid observed metadata")
		}
		// A nested ordinary writer and a nested observation must both refuse
		// under the retained same-store flock, with no second writer admitted.
		r, err := New(context.Background(), root)
		if r != nil {
			_ = r.Close()
			t.Fatal("visitor acquired a second writer")
		}
		if err == nil {
			t.Fatal("nested writer did not refuse")
		}
		nested, err := InspectSettled(context.Background(), root, selection, expected, func(SettledInspection) error { t.Fatal("nested visitor called"); return nil })
		if err == nil || nested != nil {
			t.Fatal("nested inspection acquired writer lock")
		}
		return nil
	})
	if err != nil || out == nil || visits != 1 {
		t.Fatal("closed canonical set refused", out, err)
	}
	settledNativePreserved(t, root.Path, before)
	if empty, err := InspectEmpty(context.Background(), root); err == nil || empty != nil {
		t.Fatal("InspectEmpty accepted nonempty journal")
	}
	// Descriptors and flock are released after return; a fresh writer can be
	// constructed on this disposable fixture, without an execution claim.
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal("inspection leaked writer ownership", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, root.Path, before)
}

func TestSettledInspectionNativeRefusalsPreserveOriginals(t *testing.T) {
	for _, name := range []string{"writer-active", "missing-lock", "nonempty-lock", "lock-mode", "lock-symlink", "lock-hardlink", "lock-fifo", "missing-record", "extra-record", "staging", "129-records", "directory", "symlink", "hardlink", "fifo", "record-mode", "oversize", "malformed", "duplicate-identity", "prepared", "failed", "outcome_unknown", "root-mismatch", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			root, selection, expected, entries := settledNativeFixture(t)
			path := filepath.Join(root.Path, "mutations", entries[0].key)
			lock := filepath.Join(root.Path, writerName)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "writer-active":
				r, err := New(ctx, root)
				must(err)
				t.Cleanup(func() {
					if err := r.Close(); err != nil {
						t.Error(err)
					}
				})
			case "missing-lock":
				must(os.Remove(lock))
			case "nonempty-lock":
				must(os.WriteFile(lock, []byte("retained-unknown"), 0600))
			case "lock-mode":
				must(os.Chmod(lock, 0644))
			case "lock-symlink":
				moved := filepath.Join(root.Path, "original-lock")
				must(os.Rename(lock, moved))
				must(os.Symlink(moved, lock))
			case "lock-hardlink":
				must(os.Link(lock, filepath.Join(root.Path, "lock-alias")))
			case "lock-fifo":
				must(os.Rename(lock, filepath.Join(root.Path, "original-lock")))
				must(unix.Mkfifo(lock, 0600))
			case "missing-record":
				must(os.Remove(path))
			case "extra-record":
				must(os.WriteFile(filepath.Join(root.Path, "mutations", "unexpected"), []byte("retained"), 0600))
			case "staging":
				must(os.WriteFile(filepath.Join(root.Path, "mutations", ".unknown.tmp"), []byte("retained"), 0600))
			case "129-records":
				for n := 0; n < 127; n++ {
					must(os.WriteFile(filepath.Join(root.Path, "mutations", fmt.Sprintf("%064x.json", n)), []byte("retained"), 0600))
				}
			case "directory":
				must(os.Remove(path))
				must(os.Mkdir(path, 0700))
				must(os.WriteFile(filepath.Join(path, "retained"), []byte("do not sweep"), 0600))
			case "symlink":
				must(os.Remove(path))
				must(os.Symlink(entries[1].key, path))
			case "hardlink":
				must(os.Link(path, filepath.Join(root.Path, "record-alias")))
			case "fifo":
				must(os.Remove(path))
				must(unix.Mkfifo(path, 0600))
			case "record-mode":
				must(os.Chmod(path, 0644))
			case "oversize":
				must(os.WriteFile(path, bytes.Repeat([]byte("x"), maxRecordBytes+1), 0600))
			case "malformed":
				must(os.WriteFile(path, []byte("{"), 0600))
			case "duplicate-identity":
				must(os.WriteFile(path, entries[1].raw, 0600))
			case "prepared", "failed", "outcome_unknown":
				state, err := domain.NewPrepared(expected[0].Binding)
				must(err)
				if name != "prepared" {
					f := domain.Failure{Code: "WORKSPACE_HELPER_FAILED", Source: "native-workspace"}
					if name == "outcome_unknown" {
						f.Code = "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
					}
					state, err = state.Refuse(f)
					must(err)
				}
				raw, err := encode(state)
				must(err)
				must(os.WriteFile(path, raw, 0600))
			case "root-mismatch":
				root.Inode++
			case "cancelled":
				cancel()
			}
			before := settledNativeSnapshot(t, root.Path)
			visits := 0
			out, err := InspectSettled(ctx, root, selection, expected, func(SettledInspection) error { visits++; return nil })
			if err == nil || out != nil || visits != 0 {
				t.Fatal("unsafe observation reached callback", out, err, visits)
			}
			settledNativePreserved(t, root.Path, before)
		})
	}
}

func TestSettledInspectionNativeFreshRecheckAndLateVisitor(t *testing.T) {
	for _, name := range []string{"changed-bytes", "same-bytes-new-inode", "added-staging", "removed-record", "changed-lock", "replaced-lock", "changed-directory-mode", "replaced-directory", "replaced-root", "late-cancel", "callback-error"} {
		t.Run(name, func(t *testing.T) {
			root, selection, expected, entries := settledNativeFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var before map[string]settledNativeOriginal
			visits := 0
			out, err := InspectSettled(ctx, root, selection, expected, func(SettledInspection) error {
				visits++
				path := filepath.Join(root.Path, "mutations", entries[0].key)
				lock := filepath.Join(root.Path, writerName)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				switch name {
				case "changed-bytes":
					must(os.WriteFile(path, bytes.Replace(entries[0].raw, []byte(`"bytes":12`), []byte(`"bytes":13`), 1), 0600))
				case "same-bytes-new-inode":
					must(os.Rename(path, filepath.Join(root.Path, "retained-original")))
					must(os.WriteFile(path, entries[0].raw, 0600))
				case "added-staging":
					must(os.WriteFile(filepath.Join(root.Path, "mutations", ".late.tmp"), []byte("retained"), 0600))
				case "removed-record":
					must(os.Rename(path, filepath.Join(root.Path, "retained-original")))
				case "changed-lock":
					must(os.WriteFile(lock, []byte("retained"), 0600))
				case "replaced-lock":
					must(os.Rename(lock, filepath.Join(root.Path, "retained-lock")))
					must(os.WriteFile(lock, nil, 0600))
				case "changed-directory-mode":
					must(os.Chmod(filepath.Join(root.Path, "mutations"), 0755))
				case "replaced-directory":
					must(os.Rename(filepath.Join(root.Path, "mutations"), filepath.Join(root.Path, "retained-mutations")))
					must(os.Mkdir(filepath.Join(root.Path, "mutations"), 0700))
				case "replaced-root":
					must(os.Rename(root.Path, root.Path+"-retained"))
					t.Cleanup(func() {
						if err := os.RemoveAll(root.Path + "-retained"); err != nil {
							t.Error(err)
						}
					})
					must(os.Mkdir(root.Path, 0700))
				case "late-cancel":
					cancel()
				}
				// Snapshot the TEST'S intentional substitutions. Inspection must
				// neither undo them nor touch any retained evidence afterward.
				before = settledNativeSnapshot(t, root.Path)
				if name == "replaced-root" {
					for path, original := range settledNativeSnapshot(t, root.Path+"-retained") {
						before[path] = original
					}
				}
				if name == "callback-error" {
					return errors.New("private diagnostic")
				}
				return nil
			})
			if err == nil || out != nil || visits != 1 {
				t.Fatal("changed/late visitor accepted or replayed", out, err, visits)
			}
			if name == "replaced-root" {
				current := settledNativeSnapshot(t, root.Path)
				for path, original := range settledNativeSnapshot(t, root.Path+"-retained") {
					current[path] = original
				}
				if len(before) != len(current) {
					t.Fatal("inspection changed retained roots")
				}
				for path, original := range before {
					if now, ok := current[path]; !ok || !descriptor.Stable(original.stat, now.stat) || !bytes.Equal(original.raw, now.raw) {
						t.Fatal("inspection changed retained root evidence")
					}
				}
			} else {
				settledNativePreserved(t, root.Path, before)
			}
		})
	}
}

func openDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Skip("descriptor table is not readable here")
	}
	return len(entries)
}

func streamFixture(t *testing.T, records int, prepare ...func(mutations string)) (*nativeSettledObservation, Root, []settledBytes, SettledSelection) {
	t.Helper()
	selection, entries := settledHistoryFixture(t, records)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	for _, f := range prepare {
		f(filepath.Join(root.Path, "mutations"))
	}
	d, err := openNativeMode(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.close() })
	return &nativeSettledObservation{d: d, ctx: context.Background()}, root, entries, selection
}

// Records are read a batch at a time and closed before they are counted: the
// table is the same size at the first and the last record, and no record
// descriptor is retained afterwards.
func TestStreamHoldsNoRecordDescriptorWhileCounting(t *testing.T) {
	o, _, entries, _ := streamFixture(t, 600)
	baseline := openDescriptors(t)
	visits, first, last := 0, 0, 0
	stamps, err := o.stream(func(key string, raw []byte) error {
		visits++
		last = openDescriptors(t)
		if visits == 1 {
			first = last
		}
		return nil
	})
	if err != nil || visits != len(entries) || len(stamps) != len(entries) {
		t.Fatalf("visits=%d stamps=%d err=%v", visits, len(stamps), err)
	}
	if first != last || first > baseline+2 || len(o.files) != 0 {
		t.Fatalf("descriptors: baseline=%d first=%d last=%d retained=%d", baseline, first, last, len(o.files))
	}
	if err := o.confirm(stamps); err != nil {
		t.Fatal(err)
	}
	if after := openDescriptors(t); after != baseline {
		t.Fatalf("descriptor table grew from %d to %d", baseline, after)
	}
}

// A record is read a second time only where it had changed just before the first
// read, since a coarse file clock could stamp another change with the same times.
func TestStreamRecheckReadsAgainWhatItsTimesCannotShow(t *testing.T) {
	for name, rewrite := range map[string]bool{"unchanged": false, "rewritten within one tick": true} {
		t.Run(name, func(t *testing.T) {
			o, root, entries, _ := streamFixture(t, 30)
			time.Sleep(2 * stampMargin)
			fresh := filepath.Join(root.Path, "mutations", entries[3].key)
			write(t, fresh, entries[3].raw, 0600)
			stamps, err := o.stream(func(string, []byte) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			for key, stamp := range stamps {
				if (stamp.sum != nil) != (key == entries[3].key) {
					t.Fatalf("record %s: digest kept is %t", key, stamp.sum != nil)
				}
			}
			if rewrite {
				raw := append([]byte(nil), entries[3].raw...)
				raw[len(raw)/2] ^= 0x01
				write(t, fresh, raw, 0600)
				// What a tick that covers both writes would leave.
				var now unix.Stat_t
				if err := unix.Lstat(fresh, &now); err != nil {
					t.Fatal(err)
				}
				stamp := stamps[entries[3].key]
				stamp.mtime, stamp.ctime = now.Mtim, now.Ctim
				stamps[entries[3].key] = stamp
			}
			var mu sync.Mutex
			var opened []string
			o.d.opened = func(key string) {
				mu.Lock()
				defer mu.Unlock()
				opened = append(opened, key)
			}
			if err := o.confirm(stamps); (err != nil) != rewrite {
				t.Fatal(err)
			}
			if !slices.Equal(opened, []string{entries[3].key}) {
				t.Fatal("opened", opened)
			}
		})
	}
}

// A time in the future is no older than any read.
func TestStampKeepsTheDigestOfARecordStampedAhead(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		age  time.Duration
		kept bool
	}{"old": {age: time.Second}, "just written": {kept: true}, "ahead": {age: -time.Hour, kept: true}} {
		at, err := unix.TimeToTimespec(now.Add(-c.age))
		if err != nil {
			t.Fatal(err)
		}
		if got := stampRead(unix.Stat_t{Mtim: at, Ctim: at}, []byte("x"), now).sum != nil; got != c.kept {
			t.Fatal(name, got)
		}
	}
}

func TestStreamRecheckRefusesEveryKindOfChange(t *testing.T) {
	changes := map[string]func(t *testing.T, mutations string, entries []settledBytes){
		"same-bytes-new-inode": func(t *testing.T, mutations string, entries []settledBytes) {
			replacement := filepath.Join(mutations, "..", "replacement")
			write(t, replacement, entries[3].raw, 0600)
			if err := os.Rename(replacement, filepath.Join(mutations, entries[3].key)); err != nil {
				t.Fatal(err)
			}
		},
		"changed-bytes-same-size": func(t *testing.T, mutations string, entries []settledBytes) {
			raw := append([]byte(nil), entries[3].raw...)
			raw[len(raw)/2] ^= 0x01
			write(t, filepath.Join(mutations, entries[3].key), raw, 0600)
		},
		"touched": func(t *testing.T, mutations string, entries []settledBytes) {
			now := time.Now().Add(time.Hour)
			if err := os.Chtimes(filepath.Join(mutations, entries[3].key), now, now); err != nil {
				t.Fatal(err)
			}
		},
		"removed": func(t *testing.T, mutations string, entries []settledBytes) {
			if err := os.Remove(filepath.Join(mutations, entries[3].key)); err != nil {
				t.Fatal(err)
			}
		},
		"added": func(t *testing.T, mutations string, entries []settledBytes) {
			write(t, filepath.Join(mutations, strings.Repeat("0", 64)+".json"), entries[3].raw, 0600)
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			o, root, entries, _ := streamFixture(t, 30)
			stamps, err := o.stream(func(string, []byte) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			change(t, filepath.Join(root.Path, "mutations"), entries)
			after := settledNativeSnapshot(t, root.Path)
			if err := o.confirm(stamps); err == nil {
				t.Fatal("a changed store passed the recheck")
			}
			settledNativePreserved(t, root.Path, after)
		})
	}
}

// The last listing and stat of every name is what catches a record that changed
// after it was read.
func TestStreamConfirmCatchesAnInPlaceChange(t *testing.T) {
	o, root, entries, _ := streamFixture(t, 30)
	stamps, err := o.stream(func(string, []byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root.Path, "mutations", entries[5].key), append(entries[5].raw[:len(entries[5].raw):len(entries[5].raw)], '\n'), 0600)
	if err := o.confirm(stamps); err == nil {
		t.Fatal("in-place change after the record was read passed")
	}
}

func TestStreamRefusesNameThatIsNotARecordKey(t *testing.T) {
	o, _, _, _ := streamFixture(t, 30, func(mutations string) {
		write(t, filepath.Join(mutations, "notes.txt"), []byte("x"), 0600)
	})
	_, err := o.stream(func(string, []byte) error { return nil })
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_SETTLED")
}

func TestStreamCancellationStopsAndReleasesDescriptors(t *testing.T) {
	o, _, _, _ := streamFixture(t, 600)
	baseline := openDescriptors(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o.ctx = ctx
	visits := 0
	_, err := o.stream(func(string, []byte) error {
		if visits++; visits == 40 {
			cancel()
		}
		return nil
	})
	if err == nil || visits >= 600 {
		t.Fatalf("cancelled stream went on: visits=%d err=%v", visits, err)
	}
	if after := openDescriptors(t); after != baseline {
		t.Fatalf("descriptor table grew from %d to %d", baseline, after)
	}
}

// A qualification error is kept, the visitor is not called again, and the rest
// of the store is still read so an unobservable record can outrank it.
func TestStreamVisitorErrorIsKeptAndDescriptorsReleased(t *testing.T) {
	o, _, _, _ := streamFixture(t, 600)
	baseline := openDescriptors(t)
	visits := 0
	_, err := o.stream(func(string, []byte) error {
		if visits++; visits == 7 {
			return preservedRefusal()
		}
		return nil
	})
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_PRESERVED")
	if visits != 7 || openDescriptors(t) != baseline {
		t.Fatalf("visits=%d descriptors=%d baseline=%d", visits, openDescriptors(t), baseline)
	}
}

// A cancellation after qualification must not lose the one UNKNOWN bit: the
// caller still sees it next to the refusal.
func TestFreshStreamLateCancellationKeepsUnknown(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 90)
	entries = append(entries, unsettledWrite(t))
	r, root := freshStoreOver(t, selection, entries)
	before := settledNativeSnapshot(t, root.Path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	unknown, err := r.inspectProcessHistoryStream(ctx, selection, cancel)
	if err == nil || !unknown {
		t.Fatalf("late cancellation lost UNKNOWN: unknown=%v err=%v", unknown, err)
	}
	settledNativePreserved(t, root.Path, before)
}

// A record replaced between qualification and the final recheck gives
// UNAVAILABLE, and the replacement is left exactly as found.
func TestFreshStreamReplacementBeforeRecheckRefuses(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 90)
	r, root := freshStoreOver(t, selection, entries)
	path := filepath.Join(root.Path, "mutations", entries[10].key)
	var after map[string]settledNativeOriginal
	unknown, err := r.inspectProcessHistoryStream(context.Background(), selection, func() {
		replacement := filepath.Join(root.Path, "replacement")
		write(t, replacement, entries[10].raw, 0600)
		if err := os.Rename(replacement, path); err != nil {
			t.Fatal(err)
		}
		after = settledNativeSnapshot(t, root.Path)
	})
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if unknown {
		t.Fatal("settled history reported unknown")
	}
	settledNativePreserved(t, root.Path, after)
}

// The inspection borrows the writer's lock and never releases or takes another.
func TestFreshStreamKeepsTheWriterLock(t *testing.T) {
	selection, entries := settledHistoryFixture(t, 30)
	r, root := freshStoreOver(t, selection, entries)
	if _, err := r.InspectFreshProcesses(context.Background(), selection); err != nil {
		t.Fatal(err)
	}
	if other, err := New(context.Background(), root); err == nil {
		if other != nil {
			_ = other.Close()
		}
		t.Fatal("the inspection released the writer lock")
	}
}

// The inspection keeps state, not records. After a stream of 24 MiB of output
// records and a full collection, what is still live is far below the size of
// the store. The qualifier and the stamps are held to the end so the
// measurement is of exactly what the inspection retains, and it does not depend
// on when the collector happens to run.
func TestStreamRetainsStateNotRecordBytes(t *testing.T) {
	selection, entries, total := largeOutputTerminals(t, 24<<20)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	files := len(entries)
	entries = nil
	d, err := openNativeMode(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	o := &nativeSettledObservation{d: d, ctx: context.Background()}
	q, err := newHistoryQualifier(context.Background(), selection)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	stamps, err := o.stream(q.add)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var live runtime.MemStats
	runtime.ReadMemStats(&live)
	if grown := int64(live.HeapAlloc) - int64(base.HeapAlloc); grown > total/32 {
		t.Fatalf("%d bytes stay live after streaming %d files totalling %d bytes", grown, files, total)
	}
	unknown, err := q.finish()
	runtime.KeepAlive(stamps)
	if err != nil || unknown {
		t.Fatalf("unknown=%v err=%v", unknown, err)
	}
}

// A failed directory read is unavailable even when the batch it returned holds a
// name that is not a record key, and a later failure is not masked either.
func TestWalkFailedReadOutranksInvalidName(t *testing.T) {
	o := &nativeSettledObservation{ctx: context.Background()}
	valid := strings.Repeat("a", 64) + ".json"
	cases := map[string][]struct {
		names []string
		err   error
	}{
		"invalid-name-with-failed-read": {{[]string{"notes.txt"}, errors.New("EIO")}},
		"valid-name-then-failed-read":   {{[]string{valid}, nil}, {nil, errors.New("EIO")}},
		"invalid-name-without-failure":  {{[]string{"notes.txt"}, nil}},
	}
	want := map[string]string{
		"invalid-name-with-failed-read": "COMPUTER_MUTATION_STORE_UNAVAILABLE",
		"valid-name-then-failed-read":   "COMPUTER_MUTATION_STORE_UNAVAILABLE",
		"invalid-name-without-failure":  "COMPUTER_MUTATION_STORE_NOT_SETTLED",
	}
	for name, batches := range cases {
		t.Run(name, func(t *testing.T) {
			next := 0
			err := o.walk(func(int) ([]string, error) {
				b := batches[next]
				next++
				return b.names, b.err
			}, func([]string) error { return nil })
			code(t, err, want[name])
		})
	}
}

// AUTHOR NOT RUN: reserved for Lead's exclusive native lane. These tests use
// disposable stores and synthetic receipts, never owner profiles or live effects.
func interruptedChatSettledNativeFixture(t *testing.T) (Root, SettledSelection, []ExpectedSettledRecord, []settledBytes) {
	t.Helper()
	selection, expected, entries := interruptedChatSettledPureFixture(t)
	return settledNativeFixtureForRecords(t, selection, expected, entries)
}

func TestInterruptedChatSettledInspectionNativeExactSetPreservedAndWriterHeld(t *testing.T) {
	root, selection, expected, _ := interruptedChatSettledNativeFixture(t)
	before := settledNativeSnapshot(t, root.Path)
	visits := 0
	out, err := InspectInterruptedChatSettled(context.Background(), root, selection, expected, func(meta InterruptedChatSettledInspection) error {
		visits++
		if meta.Root != root || meta.MutationsInode == 0 || meta.LockInode == 0 || len(meta.Retained) != 5 {
			t.Fatal("invalid observation metadata")
		}
		for n, r := range meta.Retained {
			if n > 0 && meta.Retained[n-1].Key >= r.Key {
				t.Fatal("retained inventory is not sorted and unique")
			}
		}
		r, err := New(context.Background(), root)
		if r != nil {
			_ = r.Close()
			t.Fatal("visitor acquired another writer")
		}
		if err == nil {
			t.Fatal("writer did not refuse")
		}
		if nested, err := InspectInterruptedChatSettled(context.Background(), root, selection, expected, func(InterruptedChatSettledInspection) error { t.Fatal("nested visitor called"); return nil }); err == nil || nested != nil {
			t.Fatal("nested inspection acquired held writer lock")
		}
		meta.Retained[0] = SettledRetainedRecord{}
		return nil
	})
	if err != nil || out == nil || visits != 1 || out.Retained[0].Key == "" {
		t.Fatal("closed canonical set refused", err)
	}
	settledNativePreserved(t, root.Path, before)
	if out, err := InspectSettled(context.Background(), root, selection, expected[:2], func(SettledInspection) error { t.Fatal("old visitor called"); return nil }); err == nil || out != nil {
		t.Fatal("original inspector accepted five-record inventory")
	}
	if empty, err := InspectEmpty(context.Background(), root); err == nil || empty != nil {
		t.Fatal("InspectEmpty accepted five records")
	}
	r, err := New(context.Background(), root)
	if err != nil {
		t.Fatal("inspection leaked writer lock", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	settledNativePreserved(t, root.Path, before)
}

func TestInterruptedChatSettledInspectionNativeRefusalsPreserveOriginals(t *testing.T) {
	for _, name := range []string{"writer-held", "missing", "extra", "hardlink", "symlink", "missing-lock", "lock-hardlink"} {
		t.Run(name, func(t *testing.T) {
			root, selection, expected, entries := interruptedChatSettledNativeFixture(t)
			path := filepath.Join(root.Path, "mutations", entries[4].key)
			lock := filepath.Join(root.Path, writerName)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "writer-held":
				r, err := New(context.Background(), root)
				must(err)
				t.Cleanup(func() {
					if err := r.Close(); err != nil {
						t.Error(err)
					}
				})
			case "missing":
				must(os.Rename(path, filepath.Join(root.Path, "retained-conflict")))
			case "extra":
				must(os.WriteFile(filepath.Join(root.Path, "mutations", ".retained.tmp"), []byte("retained"), 0600))
			case "hardlink":
				must(os.Link(path, filepath.Join(root.Path, "conflict-alias")))
			case "symlink":
				must(os.Rename(path, filepath.Join(root.Path, "retained-conflict")))
				must(os.Symlink(filepath.Join(root.Path, "retained-conflict"), path))
			case "missing-lock":
				must(os.Rename(lock, filepath.Join(root.Path, "retained-lock")))
			case "lock-hardlink":
				must(os.Link(lock, filepath.Join(root.Path, "lock-alias")))
			}
			before := settledNativeSnapshot(t, root.Path)
			out, err := InspectInterruptedChatSettled(context.Background(), root, selection, expected, func(InterruptedChatSettledInspection) error { t.Fatal("unsafe set reached visitor"); return nil })
			if err == nil || out != nil {
				t.Fatal("unsafe native inventory accepted")
			}
			settledNativePreserved(t, root.Path, before)
		})
	}
}

func TestInterruptedChatSettledInspectionNativeFreshRecheck(t *testing.T) {
	for _, name := range []string{"changed-completed", "changed-conflict", "same-bytes-new-inode", "extra", "removed", "changed-lock", "late-hardlink", "cancel-visitor", "callback-error"} {
		t.Run(name, func(t *testing.T) {
			root, selection, expected, entries := interruptedChatSettledNativeFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var before map[string]settledNativeOriginal
			visits := 0
			out, err := InspectInterruptedChatSettled(ctx, root, selection, expected, func(InterruptedChatSettledInspection) error {
				visits++
				path := filepath.Join(root.Path, "mutations", entries[4].key)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				switch name {
				case "changed-completed":
					must(os.WriteFile(filepath.Join(root.Path, "mutations", entries[0].key), bytes.Replace(entries[0].raw, []byte(`"bytes":12`), []byte(`"bytes":13`), 1), 0600))
				case "changed-conflict":
					must(os.WriteFile(path, bytes.Replace(entries[4].raw, []byte("WORKSPACE_MUTATION_CONFLICT"), []byte("WORKSPACE_HELPER_FAILED"), 1), 0600))
				case "same-bytes-new-inode":
					must(os.Rename(path, filepath.Join(root.Path, "retained-conflict")))
					must(os.WriteFile(path, entries[4].raw, 0600))
				case "extra":
					must(os.WriteFile(filepath.Join(root.Path, "mutations", ".late.tmp"), []byte("retained"), 0600))
				case "removed":
					must(os.Rename(path, filepath.Join(root.Path, "retained-conflict")))
				case "changed-lock":
					must(os.WriteFile(filepath.Join(root.Path, writerName), []byte("retained"), 0600))
				case "late-hardlink":
					must(os.Link(path, filepath.Join(root.Path, "conflict-alias")))
				case "cancel-visitor":
					cancel()
				}
				before = settledNativeSnapshot(t, root.Path)
				if name == "callback-error" {
					return errors.New("private diagnostic")
				}
				return nil
			})
			if err == nil || out != nil || visits != 1 {
				t.Fatal("changed observation accepted or visitor replayed", err)
			}
			settledNativePreserved(t, root.Path, before)
		})
	}
}
