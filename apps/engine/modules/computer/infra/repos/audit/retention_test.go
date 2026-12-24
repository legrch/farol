//go:build darwin || linux

package audit

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestOldAndOverBudgetSegmentsGoWithTheirIndexes(t *testing.T) {
	directory := private(t)
	day := audit.Day.Milliseconds()
	now := start
	limits := audit.Kept
	limits.Entries = 2
	r := New(directory, limits, clockAt(now))
	for n, at := range []int64{now - 31*day, now - 3*day, now - 2*day, now - day} {
		if err := r.Append([]audit.Entry{entryAt(n, at)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SaveCounters("1000000000000-00000000-0000-4000-8000-000000000000", audit.Counters{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(); err != nil {
		t.Fatal(err)
	}
	indexes, _ := filepath.Glob(filepath.Join(directory, "*.index.json"))
	stale, _ := filepath.Glob(filepath.Join(directory, "*.diagnostics.json"))
	if len(segments(t, directory)) != 2 || len(indexes) != 2 || len(stale) != 0 {
		t.Fatal(segments(t, directory), indexes, stale)
	}
	// The segment being written may go; the next record begins another.
	limits.Entries = 0
	r.limits = limits
	if err := r.Prune(); err != nil || r.segment != "" {
		t.Fatal(err, r.segment)
	}
}

func TestAMissingDamagedOrStaleIndexIsWrittenAgain(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start-audit.Day.Milliseconds()), entryAt(2, start)}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(); err != nil {
		t.Fatal(err)
	}
	index := segments(t, directory)[0] + ".index.json"
	want, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"", "not json", `{"minAt":1,"maxAt":2,"count":9}`} {
		if damage == "" {
			err = os.Remove(index)
		} else {
			err = os.WriteFile(index, []byte(damage), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		// A new owner holds no earlier read of this segment.
		if err := New(directory, audit.Kept, clockAt(start)).Prune(); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(index); err != nil || string(got) != string(want) {
			t.Fatalf("%q left %s %v", damage, got, err)
		}
	}
}

// grown is a segment too large to be read, named by its time.
func grown(t *testing.T, directory string, at int64) {
	t.Helper()
	name := strconv.FormatInt(at, 10) + "-00000000-0000-4000-8000-000000000009.jsonl"
	if err := os.WriteFile(filepath.Join(directory, name), make([]byte, audit.Kept.SegmentBytes+audit.Slack+1), 0o600); err != nil {
		t.Fatal(err)
	}
}

func kept(r *Repository) (ids []string, corrupt int64) {
	read := r.Read(nil)
	for _, entry := range read.Entries {
		ids = append(ids, entry.ID[len(entry.ID)-1:])
	}
	slices.Sort(ids)
	return ids, read.Corrupt
}

// A wanted change against the TypeScript writer, which counted a segment it
// could not read as a full log and so deleted every readable one.
func TestASegmentTooLargeToReadNeverPushesOutReadableHistory(t *testing.T) {
	for _, huge := range [][]int64{{start + 1000}, {start - 1000, start + 1000, start + 2000}} {
		directory := private(t)
		r := New(directory, audit.Kept, clockAt(start))
		if err := r.Append([]audit.Entry{entryAt(1, start)}); err != nil {
			t.Fatal(err)
		}
		for _, at := range huge {
			grown(t, directory, at)
		}
		for n := 2; n < 4; n++ {
			if err := errors.Join(r.Prune(), r.Append([]audit.Entry{entryAt(n, start)}), r.Prune()); err != nil {
				t.Fatal(err)
			}
		}
		if ids, corrupt := kept(r); !slices.Equal(ids, []string{"1", "2", "3"}) || corrupt != int64(len(huge)) {
			t.Fatal(ids, corrupt, segments(t, directory))
		}
		// Past the byte budget the unreadable ones go, and only they.
		r.limits.Bytes = 64 * 1024
		if err := r.Prune(); err != nil {
			t.Fatal(err)
		}
		if ids, corrupt := kept(r); !slices.Equal(ids, []string{"1", "2", "3"}) || corrupt != 0 || len(segments(t, directory)) != 1 {
			t.Fatal(ids, corrupt, segments(t, directory))
		}
	}
}

func TestASegmentAlreadyTooLargeIsLeftAndANewOneBegun(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	active := segments(t, directory)[0]
	damage := make([]byte, audit.Kept.SegmentBytes+audit.Slack)
	file, err := os.OpenFile(active, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.Write(damage)
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(active)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Append([]audit.Entry{entryAt(2, start)}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(active)
	if err != nil || !bytes.Equal(before, after) || len(segments(t, directory)) != 2 {
		t.Fatal(err, len(before), len(after), segments(t, directory))
	}
	if ids, corrupt := kept(r); !slices.Equal(ids, []string{"2"}) || corrupt != 1 {
		t.Fatal(ids, corrupt)
	}
}

// A read that fails now says nothing about what the segment holds, so the pass
// deletes nothing: the newest segment is not the one with no readable record.
func TestAFailedReadOfASegmentDeletesNothing(t *testing.T) {
	directory := private(t)
	limits := audit.Kept
	limits.SegmentBytes = 1
	r := New(directory, limits, clockAt(start))
	for n := 1; n < 3; n++ {
		if err := errors.Join(r.Append([]audit.Entry{entryAt(n, start+int64(n))}), r.Prune()); err != nil {
			t.Fatal(err)
		}
	}
	// The budget holds two segments and their indexes exactly.
	files, err := filepath.Glob(filepath.Join(directory, "*.jsonl*"))
	if err != nil {
		t.Fatal(err)
	}
	r.limits.Bytes = 0
	for _, name := range files {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		r.limits.Bytes += info.Size()
	}
	if err := r.Append([]audit.Entry{entryAt(3, start+3)}); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("input/output error")
	load := r.load
	r.load = func(*os.File, int64) ([]byte, error) {
		r.load = load
		return nil, broken
	}
	if err := r.Prune(); !errors.Is(err, broken) || len(segments(t, directory)) != 3 {
		t.Fatal(err, segments(t, directory))
	}
	if err := r.Prune(); err != nil {
		t.Fatal(err)
	}
	if ids, corrupt := kept(r); !slices.Equal(ids, []string{"2", "3"}) || corrupt != 0 {
		t.Fatal(ids, corrupt)
	}
	newest := segments(t, directory)[1]
	if index, err := os.ReadFile(newest + ".index.json"); err != nil || !bytes.Contains(index, []byte(`"count":1`)) {
		t.Fatal(string(index), err)
	}
}

// One segment that cannot be indexed, for its mode or for its side file, must
// not stop the log from being cut: it would grow without end.
func TestASegmentThatCannotBeIndexedStopsNoRetention(t *testing.T) {
	for name, damage := range map[string]func(segment string) error{
		"another mode": func(segment string) error { return os.Chmod(segment, 0o640) },
		// Root opens it whatever its mode says.
		"no mode": func(segment string) error { return os.Chmod(segment, 0) },
		"side file not written": func(segment string) error {
			return os.Mkdir(segment+".index.json", 0o700)
		},
	} {
		if name == "no mode" && os.Getuid() == 0 {
			continue
		}
		directory := private(t)
		r := New(directory, audit.Kept, clockAt(start))
		for n, at := range []int64{start - 31*audit.Day.Milliseconds(), start} {
			if err := r.Append([]audit.Entry{entryAt(n, at)}); err != nil {
				t.Fatal(err)
			}
		}
		written := segments(t, directory)
		if len(written) != 2 {
			t.Fatal(name, written)
		}
		if err := damage(written[1]); err != nil {
			t.Fatal(err)
		}
		_ = r.Prune()
		if left := segments(t, directory); !slices.Equal(left, written[1:]) {
			t.Error(name, left)
		}
	}
}

// A temporary file that a crash left goes after a day, and nothing else does.
func TestATemporaryFileACrashLeftIsRemovedAfterADay(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	left := func(name string, age time.Duration) string {
		path, at := filepath.Join(directory, name), time.UnixMilli(start).Add(-age)
		if err := errors.Join(os.WriteFile(path, []byte("x"), 0o600), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old, fresh := left("old.tmp", 25*time.Hour), left("fresh.tmp", time.Hour)
	other := left("other.txt", 25*time.Hour)
	if err := r.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("left", err)
	}
	for _, path := range []string{fresh, other} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal(err)
		}
	}
	if len(segments(t, directory)) != 1 {
		t.Fatal(segments(t, directory))
	}
}

// Every call of a tool appends, and every append prunes: what a long log holds
// is neither opened nor read again for it.
func TestAnAppendToALongLogOpensAndReadsNothingOfItsPast(t *testing.T) {
	directory := private(t)
	limits := audit.Kept
	limits.SegmentBytes = 1000
	r := New(directory, limits, clockAt(start))
	record := func(n int) {
		t.Helper()
		if err := errors.Join(r.Append([]audit.Entry{entryAt(n, start+int64(n))}), r.Prune()); err != nil {
			t.Fatal(err)
		}
	}
	for n := range 40 {
		record(n)
	}
	// A segment begun now, so that the next record extends it.
	r.segment = ""
	record(40)
	past := len(segments(t, directory))
	if past < 5 {
		t.Fatal("segments", past)
	}
	opened, read, synced := 0, 0, 0
	open, load, sync := r.openFile, r.load, r.sync
	r.sync = func(file *os.File) error {
		synced++
		return sync(file)
	}
	r.openFile = func(path string, flags int, mode os.FileMode) (*os.File, error) {
		opened++
		return open(path, flags, mode)
	}
	r.load = func(file *os.File, size int64) ([]byte, error) {
		read++
		return load(file, size)
	}
	record(41)
	// The segment to append to, the same to judge it, its side file to compare
	// and the one that replaces it.
	// Two fsyncs: the records and the index of their segment.
	if opened != 4 || read != 0 || synced != 2 || len(segments(t, directory)) != past {
		t.Fatal(opened, read, synced, len(segments(t, directory)), past)
	}
	// What was not read is what reading would have found.
	for _, name := range segments(t, directory) {
		held, err := os.ReadFile(name + ".index.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(os.Remove(name+".index.json"), New(directory, limits, clockAt(start)).Prune()); err != nil {
			t.Fatal(err)
		}
		if again, err := os.ReadFile(name + ".index.json"); err != nil || !bytes.Equal(held, again) {
			t.Fatalf("%s kept %s, a reading finds %s %v", name, held, again, err)
		}
	}
}
