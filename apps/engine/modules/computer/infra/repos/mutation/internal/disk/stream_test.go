//go:build darwin || linux

package disk

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
)

// settledBytes is one record of a store. An observation reads bytes and never
// their meaning, so these records only have to have keys.
type settledBytes struct {
	key string
	raw []byte
}

func settledRecords(records int) []settledBytes {
	entries := make([]settledBytes, records)
	for n := range entries {
		raw := []byte(fmt.Sprintf("record %d\n", n))
		entries[n] = settledBytes{
			key: fmt.Sprintf("%x.json", sha256.Sum256(raw)),
			raw: raw,
		}
	}
	return entries
}

func code(t *testing.T, err error, want string) {
	t.Helper()
	var f *fault.Failure
	if !errors.As(err, &f) || f.Code != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

func write(t *testing.T, path string, raw []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
}

func settledNativeFixtureForRecords(t *testing.T, entries []settledBytes) Root {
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
	// Supply the existing writer lock.
	if err := os.WriteFile(filepath.Join(path, writerName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	root := Root{
		Path:     path,
		Device:   uint64(s.Dev),
		Inode:    s.Ino,
		OwnerUID: s.Uid,
	}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(path, "mutations", e.key), e.raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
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

func streamFixture(t *testing.T, records int, prepare ...func(mutations string)) (*NativeSettledObservation, Root, []settledBytes) {
	t.Helper()
	entries := settledRecords(records)
	root := settledNativeFixtureForRecords(t, entries)
	for _, f := range prepare {
		f(filepath.Join(root.Path, "mutations"))
	}
	d, err := openNativeMode(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return &NativeSettledObservation{
		D:   d,
		Ctx: context.Background(),
	}, root, entries
}

func openDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Skip("descriptor table is not readable here")
	}
	return len(entries)
}

// stream hands every record to visit after the names pass, one at a time and in
// the order of the listing, as an inspection of the history does.
func (o *NativeSettledObservation) stream(visit func(key string, raw []byte) error) (map[string]recordStamp, error) {
	if err := o.StreamNames(); err != nil {
		return nil, err
	}
	return o.StreamRecords(func(key string, raw []byte) RecordStep {
		return func() error { return visit(key, raw) }
	}, nil)
}

// Records are read a batch at a time and closed before they are counted: the
// table is the same size at the first and the last record, and no record
// descriptor is retained afterwards.
func TestStreamHoldsNoRecordDescriptorWhileCounting(t *testing.T) {
	o, _, entries := streamFixture(t, 600)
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
	if first != last || first > baseline+2 {
		t.Fatalf("descriptors: baseline=%d first=%d last=%d", baseline, first, last)
	}
	if err := o.Confirm(stamps); err != nil {
		t.Fatal(err)
	}
	if after := openDescriptors(t); after != baseline {
		t.Fatalf("descriptor table grew from %d to %d", baseline, after)
	}
}

func TestStreamRefusesNameThatIsNotARecordKey(t *testing.T) {
	o, _, _ := streamFixture(t, 30, func(mutations string) {
		write(t, filepath.Join(mutations, "notes.txt"), []byte("x"), 0600)
	})
	_, err := o.stream(func(string, []byte) error { return nil })
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_SETTLED")
}

func TestStreamCancellationStopsAndReleasesDescriptors(t *testing.T) {
	o, _, _ := streamFixture(t, 600)
	baseline := openDescriptors(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o.Ctx = ctx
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
	o, _, _ := streamFixture(t, 600)
	baseline := openDescriptors(t)
	visits := 0
	_, err := o.stream(func(string, []byte) error {
		if visits++; visits == 7 {
			return fault.NewFailure("COMPUTER_MUTATION_STORE_NOT_PRESERVED")
		}
		return nil
	})
	code(t, err, "COMPUTER_MUTATION_STORE_NOT_PRESERVED")
	if visits != 7 || openDescriptors(t) != baseline {
		t.Fatalf("visits=%d descriptors=%d baseline=%d", visits, openDescriptors(t), baseline)
	}
}

// A failed directory read is unavailable even when the batch it returned holds a
// name that is not a record key, and a later failure is not masked either.
func TestWalkFailedReadOutranksInvalidName(t *testing.T) {
	o := &NativeSettledObservation{Ctx: context.Background()}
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

// An inspection opens every record once.
func TestObservationOpensEachRecordOnce(t *testing.T) {
	o, _, entries := streamFixture(t, 900)
	// Records that changed just before the start are read again.
	time.Sleep(2 * stampMargin)
	var mu sync.Mutex
	opened := map[string]int{}
	o.D.opened = func(key string) {
		mu.Lock()
		defer mu.Unlock()
		opened[key]++
	}
	stamps, err := o.stream(func(string, []byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Confirm(stamps); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if opened[entry.key] != 1 {
			t.Fatalf("record %s was opened %d times, want 1", entry.key, opened[entry.key])
		}
	}
	if len(opened) != len(entries) {
		t.Fatalf("%d records opened of %d", len(opened), len(entries))
	}
}
