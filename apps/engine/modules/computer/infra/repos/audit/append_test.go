//go:build darwin || linux

package audit

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestASegmentEndsAtItsSizeAndAtTheDay(t *testing.T) {
	directory := private(t)
	limits := audit.Kept
	limits.SegmentBytes = 200
	r := New(directory, limits, clockAt(start))
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start), entryAt(2, start), entryAt(3, start)}); err != nil {
		t.Fatal(err)
	}
	if got := len(segments(t, directory)); got != 2 {
		t.Fatal("by size", got)
	}
	if err := r.AppendEntries([]audit.Entry{entryAt(4, start+audit.Day.Milliseconds())}); err != nil {
		t.Fatal(err)
	}
	if got := len(segments(t, directory)); got != 3 {
		t.Fatal("by day", got)
	}
	if read := r.ReadEntries(repoport.ReadEntriesParams{Labels: nil}); len(read.Entries) != 4 || read.Corrupt != 0 || read.Incomplete {
		t.Fatalf("%+v", read)
	}
}

func TestAFullDiskLosesTheBatchAndTheNextRecordStandsOnItsOwn(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	write := r.write
	r.write = func(file *os.File, data []byte) error {
		_ = write(file, data[:len(data)/2])
		return syscall.ENOSPC
	}
	if err := r.AppendEntries([]audit.Entry{entryAt(2, start)}); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	r.write = write
	if err := r.AppendEntries([]audit.Entry{entryAt(3, start)}); err != nil {
		t.Fatal(err)
	}
	if got := len(segments(t, directory)); got != 1 {
		t.Fatal("segments", got)
	}
	read := r.ReadEntries(repoport.ReadEntriesParams{Labels: nil})
	if len(read.Entries) != 2 || read.Corrupt != 1 || read.Incomplete {
		t.Fatalf("%+v", read)
	}
}

func TestARestartInTheMiddleOfASegmentKeepsItAndBeginsAnother(t *testing.T) {
	directory := private(t)
	first := New(directory, audit.Kept, clockAt(start))
	if err := first.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	torn, err := os.OpenFile(segments(t, directory)[0], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := torn.WriteString(`{"id":"`); err != nil || torn.Close() != nil {
		t.Fatal(err)
	}
	second := New(directory, audit.Kept, clockAt(start+1))
	if err := second.AppendEntries([]audit.Entry{entryAt(2, start+1)}); err != nil {
		t.Fatal(err)
	}
	read := second.ReadEntries(repoport.ReadEntriesParams{Labels: nil})
	if len(segments(t, directory)) != 2 || len(read.Entries) != 2 || !read.Incomplete || read.Counters.WriteFailures != 1 || read.Corrupt != 0 {
		t.Fatalf("%+v", read)
	}
}

// What a build reads of the rows a later one wrote under a kind it does not
// have: each is left out and counted, the rows around it and their segment stay.
func TestARowOfAKindThisBuildDoesNotHaveIsSkippedAlone(t *testing.T) {
	later := entryAt(2, start)
	later.Kind = "kind.of.a.later.build"
	r := New(private(t), audit.Kept, clockAt(start))
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start), later, entryAt(3, start)}); err != nil {
		t.Fatal(err)
	}
	if err := r.PruneSegments(); err != nil {
		t.Fatal(err)
	}
	read := r.ReadEntries(repoport.ReadEntriesParams{Labels: nil})
	if len(read.Entries) != 2 || read.Corrupt != 1 || read.Incomplete {
		t.Fatalf("%+v", read)
	}
}

func TestAnOpenedUpDirectoryOrALinkedFileIsNotTheLogs(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if read := r.ReadEntries(repoport.ReadEntriesParams{Labels: nil}); read.Corrupt != 0 || len(read.Entries) != 0 {
		t.Fatalf("an absent directory: %+v", read)
	}
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if r.AppendEntries([]audit.Entry{entryAt(2, start)}) == nil || r.ReadEntries(repoport.ReadEntriesParams{Labels: nil}).Corrupt != 1 || r.ListLabels() != nil {
		t.Fatal("used an opened directory")
	}
	if err := errors.Join(os.Chmod(directory, 0o700), os.Link(segments(t, directory)[0], filepath.Join(t.TempDir(), "other"))); err != nil {
		t.Fatal(err)
	}
	if r.AppendEntries([]audit.Entry{entryAt(3, start)}) == nil || r.ReadEntries(repoport.ReadEntriesParams{Labels: nil}).Corrupt != 1 {
		t.Fatal("used a linked file")
	}
}

func TestAMissingDamagedOrStaleIndexIsWrittenAgain(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start-audit.Day.Milliseconds()), entryAt(2, start)}); err != nil {
		t.Fatal(err)
	}
	if err := r.PruneSegments(); err != nil {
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
		if err := New(directory, audit.Kept, clockAt(start)).PruneSegments(); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(index); err != nil || string(got) != string(want) {
			t.Fatalf("%q left %s %v", damage, got, err)
		}
	}
}

// A wanted change against the TypeScript writer, which counted a segment it
// could not read as a full log and so deleted every readable one.
func TestASegmentTooLargeToReadNeverPushesOutReadableHistory(t *testing.T) {
	for _, huge := range [][]int64{{start + 1000}, {start - 1000, start + 1000, start + 2000}} {
		directory := private(t)
		r := New(directory, audit.Kept, clockAt(start))
		if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
			t.Fatal(err)
		}
		for _, at := range huge {
			grown(t, directory, at)
		}
		for n := 2; n < 4; n++ {
			if err := errors.Join(r.PruneSegments(), r.AppendEntries([]audit.Entry{entryAt(n, start)}), r.PruneSegments()); err != nil {
				t.Fatal(err)
			}
		}
		if ids, corrupt := kept(r); !slices.Equal(ids, []string{"1", "2", "3"}) || corrupt != int64(len(huge)) {
			t.Fatal(ids, corrupt, segments(t, directory))
		}
		// Past the byte budget the unreadable ones go, and only they.
		r.limits.Bytes = 64 * 1024
		if err := r.PruneSegments(); err != nil {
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
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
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
	if err := r.AppendEntries([]audit.Entry{entryAt(2, start)}); err != nil {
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
		if err := errors.Join(r.AppendEntries([]audit.Entry{entryAt(n, start+int64(n))}), r.PruneSegments()); err != nil {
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
	if err := r.AppendEntries([]audit.Entry{entryAt(3, start+3)}); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("input/output error")
	load := r.load
	r.load = func(*os.File, int64) ([]byte, error) {
		r.load = load
		return nil, broken
	}
	if err := r.PruneSegments(); !errors.Is(err, broken) || len(segments(t, directory)) != 3 {
		t.Fatal(err, segments(t, directory))
	}
	if err := r.PruneSegments(); err != nil {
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
			if err := r.AppendEntries([]audit.Entry{entryAt(n, at)}); err != nil {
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
		_ = r.PruneSegments()
		if left := segments(t, directory); !slices.Equal(left, written[1:]) {
			t.Error(name, left)
		}
	}
}

// A temporary file that a crash left goes after a day, and nothing else does.
func TestATemporaryFileACrashLeftIsRemovedAfterADay(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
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
	if err := r.PruneSegments(); err != nil {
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
		if err := errors.Join(r.AppendEntries([]audit.Entry{entryAt(n, start+int64(n))}), r.PruneSegments()); err != nil {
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
		if err := errors.Join(os.Remove(name+".index.json"), New(directory, limits, clockAt(start)).PruneSegments()); err != nil {
			t.Fatal(err)
		}
		if again, err := os.ReadFile(name + ".index.json"); err != nil || !bytes.Equal(held, again) {
			t.Fatalf("%s kept %s, a reading finds %s %v", name, held, again, err)
		}
	}
}

// A line torn by a crash is ordinary. Once its segment is written no longer it
// is damage, not an append in flight, and what was written after it is whole.
func TestATornLineHidesOnlyWhatPrecedesIt(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	of := func(n int, phase string) audit.Entry {
		entry := entryAt(n, start+int64(n))
		if phase != "" {
			entry.Lifecycle = &audit.Lifecycle{
				ID:    "00000000-0000-4000-8000-0000000000aa",
				Phase: phase,
			}
		}
		return entry
	}
	if err := r.AppendEntries([]audit.Entry{of(1, ""), of(2, "started")}); err != nil {
		t.Fatal(err)
	}
	torn := segments(t, directory)[0]
	file, err := os.OpenFile(torn, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(`{"id":`)
	old := time.UnixMilli(start - 2*time.Minute.Milliseconds())
	if err := errors.Join(err, file.Close(), os.Chtimes(torn, old, old)); err != nil {
		t.Fatal(err)
	}
	// The core that starts after the crash writes a segment of its own.
	later := New(directory, audit.Kept, clockAt(start+1000))
	if err := later.AppendEntries([]audit.Entry{of(3, ""), of(4, "observed")}); err != nil {
		t.Fatal(err)
	}
	read := later.ReadEntries(repoport.ReadEntriesParams{Labels: nil})
	if read.Incomplete || read.Corrupt != 1 || read.Counters.WriteFailures != 0 {
		t.Fatal(read.Incomplete, read.Corrupt, read.Counters.WriteFailures)
	}
	// The end of a lifecycle begun before the damage is not whole either.
	if len(read.Undamaged) != 1 || !read.Undamaged[of(3, "").ID] {
		t.Fatal(read.Undamaged)
	}
}

// What a file's own size or bytes settle reads the same until the file changes,
// so the read may stand. A file that did not open may open next time.
func TestWhatAFilesFactsSettleDoesNotStopAReadStanding(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	large := filepath.Join(directory, r.name(start+1)+".jsonl")
	err := errors.Join(
		os.WriteFile(large, make([]byte, audit.Kept.SegmentBytes+audit.Slack+1), 0o600),
		os.WriteFile(filepath.Join(directory, r.name(start)+".diagnostics.json"), []byte("{"), 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if read := r.ReadEntries(repoport.ReadEntriesParams{Labels: nil}); read.Corrupt != 2 || len(read.Entries) != 1 || read.Until <= start {
		t.Fatal(read.Corrupt, len(read.Entries), read.Until)
	}
	if err := os.Chmod(large, 0o644); err != nil {
		t.Fatal(err)
	}
	if read := r.ReadEntries(repoport.ReadEntriesParams{Labels: nil}); read.Corrupt != 2 || read.Until != 0 {
		t.Fatal(read.Corrupt, read.Until)
	}
}

func TestANewSegmentSyncsTheDirectoryOnce(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	synced := 0
	var failure error
	sync := r.sync
	r.sync = func(file *os.File) error {
		if file.Name() != directory {
			return sync(file)
		}
		synced++
		return errors.Join(failure, sync(file))
	}
	failure = syscall.EIO
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); !errors.Is(err, syscall.EIO) || synced != 1 {
		t.Fatal(synced, err)
	}
	// The name of the empty segment is still not known to be kept.
	failure = nil
	for n := 2; n < 4; n++ {
		if err := r.AppendEntries([]audit.Entry{entryAt(n, start)}); err != nil || synced != 2 {
			t.Fatal(synced, err)
		}
	}
}

func TestTheNameOfTheDirectoryIsSyncedOnceItSucceeds(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := New(filepath.Join(parent, "operations"), audit.Kept, clockAt(start))
	synced := 0
	failure := error(syscall.EIO)
	sync := r.sync
	r.sync = func(file *os.File) error {
		if file.Name() != parent {
			return sync(file)
		}
		synced++
		return errors.Join(failure, sync(file))
	}
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); !errors.Is(err, syscall.EIO) || synced != 1 {
		t.Fatal(synced, err)
	}
	failure = nil
	for n := 2; n < 4; n++ {
		if err := r.AppendEntries([]audit.Entry{entryAt(n, start)}); err != nil || synced != 2 {
			t.Fatal(synced, err)
		}
	}
}
