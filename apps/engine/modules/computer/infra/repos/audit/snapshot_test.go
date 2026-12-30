//go:build darwin || linux

package audit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestAnOperationWithoutAnObservationStaysPendingAfterRestart(t *testing.T) {
	directory := private(t)
	entry := entryAt(1, start)
	entry.Outcome = "pending"
	entry.Lifecycle = &audit.Lifecycle{ID: entry.ID, Phase: "started"}
	appendedAt(t, directory, start, entry)
	before := named(t, directory, ".jsonl")
	reopened := New(directory, audit.Kept, clockAt(start+1))
	read := reopened.Read(nil)
	got := audit.Settle(read.Entries, audit.Kept.Entries)
	if read.Incomplete || read.Corrupt != 0 || !reflect.DeepEqual(got, []audit.Entry{entry}) {
		t.Fatalf("unfinished operation after restart %+v", got)
	}
	if string(named(t, directory, ".jsonl")) != string(before) {
		t.Fatal("opening the unfinished operation changed its record")
	}
}

func TestTheNewReaderReadsTheOldBytesAsTheOldOneDid(t *testing.T) {
	for _, name := range []string{"written.json", "read.json"} {
		g, snapshot := frozen(t, name)
		directory := private(t)
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		for file, text := range g.Files {
			if err := os.WriteFile(filepath.Join(directory, file), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := New(directory, audit.Kept, clockAt(g.Now))
		read := r.Read(r.Labels())
		// The second read answers from memory and must not differ.
		if again := r.Read(r.Labels()); !reflect.DeepEqual(read, again) {
			t.Fatal(name, "differs on the second read")
		}
		var want struct {
			Entries                                                                                                  []any
			CorruptLines, WriteFailures, DroppedEntries, UnmappedCodes, RejectedMetadata, UnrecordedUncertainEntries int64
			RecentRejections                                                                                         []any
			ReadIncomplete                                                                                           bool
		}
		if err := json.Unmarshal(snapshot, &want); err != nil {
			t.Fatal(err)
		}
		var got []any
		if err := json.Unmarshal(audit.Marshal(audit.Settle(read.Entries, audit.Kept.Entries)), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want.Entries) {
			t.Errorf("%s: %d entries, want %d:\n%v\n%v", name, len(got), len(want.Entries), got, want.Entries)
		}
		c := read.Counters
		// The old writer's own counters were not on disk when it read.
		if name == "read.json" {
			if read.Corrupt != want.CorruptLines || read.Incomplete != want.ReadIncomplete || c.WriteFailures != want.WriteFailures ||
				c.DroppedEntries != want.DroppedEntries || c.UnmappedCodes != want.UnmappedCodes || c.RejectedMetadata != want.RejectedMetadata ||
				c.UnrecordedUncertainEntries != want.UnrecordedUncertainEntries || len(c.RecentRejections) != len(want.RecentRejections) {
				t.Errorf("%s: %+v corrupt %d incomplete %v", name, c, read.Corrupt, read.Incomplete)
			}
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
			entry.Lifecycle = &audit.Lifecycle{ID: "00000000-0000-4000-8000-0000000000aa", Phase: phase}
		}
		return entry
	}
	if err := r.Append([]audit.Entry{of(1, ""), of(2, "started")}); err != nil {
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
	if err := later.Append([]audit.Entry{of(3, ""), of(4, "observed")}); err != nil {
		t.Fatal(err)
	}
	read := later.Read(nil)
	if read.Incomplete || read.Corrupt != 1 || read.Counters.WriteFailures != 0 {
		t.Fatal(read.Incomplete, read.Corrupt, read.Counters.WriteFailures)
	}
	// The end of a lifecycle begun before the damage is not whole either.
	if len(read.Undamaged) != 1 || !read.Undamaged[of(3, "").ID] {
		t.Fatal(read.Undamaged)
	}
}

// appendedAt writes entries the way a core started at ms does: into a segment
// of its own.
func appendedAt(t *testing.T, directory string, ms int64, entries ...audit.Entry) {
	t.Helper()
	if err := New(directory, audit.Kept, clockAt(ms)).Append(entries); err != nil {
		t.Fatal(err)
	}
}

func TestDamageInsideASegmentCutsItThere(t *testing.T) {
	directory := private(t)
	appendedAt(t, directory, start, entryAt(1, start+1))
	file, err := os.OpenFile(segments(t, directory)[0], os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	line := append(audit.Marshal(entryAt(2, start+2)), '\n')
	_, err = file.Write(append([]byte("{\"id\":\n"), line...))
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
	read := New(directory, audit.Kept, clockAt(start+1000)).Read(nil)
	if read.Corrupt != 1 || len(read.Entries) != 2 || len(read.Undamaged) != 1 || !read.Undamaged[entryAt(2, 0).ID] {
		t.Fatal(read.Corrupt, len(read.Entries), read.Undamaged)
	}
}

func TestASegmentThatCannotBeReadCutsWhatPrecedesIt(t *testing.T) {
	directory := private(t)
	for n := range 3 {
		appendedAt(t, directory, start+int64(n)*1000, entryAt(n+1, start+int64(n)))
	}
	// A file that is not private is not read.
	if err := os.Chmod(segments(t, directory)[1], 0o644); err != nil {
		t.Fatal(err)
	}
	read := New(directory, audit.Kept, clockAt(start+10_000)).Read(nil)
	if read.Corrupt != 1 || len(read.Entries) != 2 || len(read.Undamaged) != 1 || !read.Undamaged[entryAt(3, 0).ID] {
		t.Fatal(read.Corrupt, len(read.Entries), read.Undamaged)
	}
}

// What a file's own size or bytes settle reads the same until the file changes,
// so the read may stand. A file that did not open may open next time.
func TestWhatAFilesFactsSettleDoesNotStopAReadStanding(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	large := filepath.Join(directory, r.name(start+1)+".jsonl")
	err := errors.Join(
		os.WriteFile(large, make([]byte, audit.Kept.SegmentBytes+audit.Slack+1), 0o600),
		os.WriteFile(filepath.Join(directory, r.name(start)+".diagnostics.json"), []byte("{"), 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if read := r.Read(nil); read.Corrupt != 2 || len(read.Entries) != 1 || read.Until <= start {
		t.Fatal(read.Corrupt, len(read.Entries), read.Until)
	}
	if err := os.Chmod(large, 0o644); err != nil {
		t.Fatal(err)
	}
	if read := r.Read(nil); read.Corrupt != 2 || read.Until != 0 {
		t.Fatal(read.Corrupt, read.Until)
	}
}
