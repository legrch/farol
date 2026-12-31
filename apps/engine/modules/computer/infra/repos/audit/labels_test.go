//go:build darwin || linux

package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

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
		read := r.Read(repo.ReadParams{Labels: r.Labels()})
		// The second read answers from memory and must not differ.
		if again := r.Read(repo.ReadParams{Labels: r.Labels()}); !reflect.DeepEqual(read, again) {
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
