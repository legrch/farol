//go:build darwin

package mutation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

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
	d, err := openNativeMode(root, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.close() })
	return &nativeSettledObservation{d: d, ctx: context.Background()}, root, entries, selection
}

// One record descriptor at a time: the table is the same size at the first and
// the last record, and no record descriptor is retained afterwards.
func TestStreamHoldsOneRecordDescriptorAtATime(t *testing.T) {
	o, _, entries, _ := streamFixture(t, 600)
	baseline := openDescriptors(t)
	visits, first, last := 0, 0, 0
	witnesses, err := o.stream(func(key string, raw []byte) error {
		visits++
		last = openDescriptors(t)
		if visits == 1 {
			first = last
		}
		return nil
	})
	if err != nil || visits != len(entries) || len(witnesses) != len(entries) {
		t.Fatalf("visits=%d witnesses=%d err=%v", visits, len(witnesses), err)
	}
	if first != last || first > baseline+2 || len(o.files) != 0 {
		t.Fatalf("descriptors: baseline=%d first=%d last=%d retained=%d", baseline, first, last, len(o.files))
	}
	if err := o.restream(witnesses); err != nil {
		t.Fatal(err)
	}
	if after := openDescriptors(t); after != baseline {
		t.Fatalf("descriptor table grew from %d to %d", baseline, after)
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
			witnesses, err := o.stream(func(string, []byte) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			change(t, filepath.Join(root.Path, "mutations"), entries)
			after := settledNativeSnapshot(t, root.Path)
			if err := o.restream(witnesses); err == nil {
				t.Fatal("a changed store passed the recheck")
			}
			settledNativePreserved(t, root.Path, after)
		})
	}
}

// The final stat of every name is what catches a record that changed after its
// own second read.
func TestStreamSweepCatchesChangeAfterRecordWasRechecked(t *testing.T) {
	o, root, entries, _ := streamFixture(t, 30)
	witnesses, err := o.stream(func(string, []byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := o.sweep(witnesses); err != nil {
		t.Fatalf("unchanged store failed the sweep: %v", err)
	}
	write(t, filepath.Join(root.Path, "mutations", entries[5].key), append(entries[5].raw[:len(entries[5].raw):len(entries[5].raw)], '\n'), 0600)
	if err := o.sweep(witnesses); err == nil {
		t.Fatal("in-place change after the record was rechecked passed the sweep")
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
// the store. The qualifier and the witnesses are held to the end so the
// measurement is of exactly what the inspection retains, and it does not depend
// on when the collector happens to run.
func TestStreamRetainsStateNotRecordBytes(t *testing.T) {
	selection, entries, total := largeOutputTerminals(t, 24<<20)
	root, _, _, _ := settledNativeFixtureForRecords(t, selection, nil, entries)
	files := len(entries)
	entries = nil
	d, err := openNativeMode(root, false)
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
	witnesses, err := o.stream(q.add)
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
	runtime.KeepAlive(witnesses)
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
			}, func(string) error { return nil })
			code(t, err, want[name])
		})
	}
}
