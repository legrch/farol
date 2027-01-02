//go:build darwin || linux

package audit

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestAnOperationWithoutAnObservationStaysPendingAfterRestart(t *testing.T) {
	directory := private(t)
	entry := entryAt(1, start)
	entry.Outcome = "pending"
	entry.Lifecycle = &audit.Lifecycle{
		ID:    entry.ID,
		Phase: "started",
	}
	appendedAt(t, directory, start, entry)
	before := named(t, directory, ".jsonl")
	reopened := New(directory, audit.Kept, clockAt(start+1))
	read := reopened.ReadEntries(repoport.ReadEntriesParams{Labels: nil})
	got := audit.Settle(read.Entries, audit.Kept.Entries)
	if read.Incomplete || read.Corrupt != 0 || !reflect.DeepEqual(got, []audit.Entry{entry}) {
		t.Fatalf("unfinished operation after restart %+v", got)
	}
	if string(named(t, directory, ".jsonl")) != string(before) {
		t.Fatal("opening the unfinished operation changed its record")
	}
}

// appendedAt writes entries the way a core started at ms does: into a segment
// of its own.
func appendedAt(t *testing.T, directory string, ms int64, entries ...audit.Entry) {
	t.Helper()
	if err := New(directory, audit.Kept, clockAt(ms)).AppendEntries(entries); err != nil {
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
	line := append(fields.Marshal(entryAt(2, start+2)), '\n')
	_, err = file.Write(append([]byte("{\"id\":\n"), line...))
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
	read := New(directory, audit.Kept, clockAt(start+1000)).ReadEntries(repoport.ReadEntriesParams{Labels: nil})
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
	read := New(directory, audit.Kept, clockAt(start+10_000)).ReadEntries(repoport.ReadEntriesParams{Labels: nil})
	if read.Corrupt != 1 || len(read.Entries) != 2 || len(read.Undamaged) != 1 || !read.Undamaged[entryAt(3, 0).ID] {
		t.Fatal(read.Corrupt, len(read.Entries), read.Undamaged)
	}
}
