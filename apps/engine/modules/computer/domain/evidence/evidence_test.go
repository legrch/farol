package evidence

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// recorded is one case the desktop's report builder was run over: what it was
// given, beside the file it wrote.
type recorded struct {
	Facts struct {
		GeneratedAt  string
		Build        Build
		Runtime      Runtime
		Capabilities Capabilities
		Embedded     Embedded
		Tasks        Tasks
	}
	Settings json.RawMessage
	Error    string
	Log      *struct {
		Lines      []json.RawMessage
		Read       json.RawMessage
		Writer     json.RawMessage
		Corrupt    int64
		Incomplete bool
		Active     []string
	}
}

// The reports are byte for byte what the desktop's TypeScript wrote for the
// same log lines, settings and facts.
func TestReportIsTheRecordedFile(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "*.input.json"))
	if err != nil || len(inputs) != 9 {
		t.Fatal(inputs, err)
	}
	for _, path := range inputs {
		name := strings.TrimSuffix(filepath.Base(path), ".input.json")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var in recorded
			if err := json.Unmarshal(raw, &in); err != nil {
				t.Fatal(err)
			}
			settings := Settings{Code: in.Error}
			if in.Settings != nil {
				if settings.Document, err = document.Read(in.Settings); err != nil {
					t.Fatal(err)
				}
			}
			var operations *Operations
			if in.Log != nil {
				counters, readOK := audit.ParseCounters(in.Log.Read)
				written, writerOK := audit.ParseCounters(in.Log.Writer)
				if !readOK || !writerOK {
					t.Fatal("counts not read", string(in.Log.Read), string(in.Log.Writer))
				}
				counters.Add(written)
				operations = &Operations{
					Counters:   counters,
					Corrupt:    in.Log.Corrupt,
					Incomplete: in.Log.Incomplete,
					Active:     in.Log.Active,
				}
				for _, line := range in.Log.Lines {
					var compact bytes.Buffer
					if err := json.Compact(&compact, line); err != nil {
						t.Fatal(err)
					}
					entry, ok := audit.Stored(compact.Bytes(), settings.Labels())
					if !ok {
						t.Fatal("line not stored", compact.String())
					}
					operations.Entries = append(operations.Entries, entry)
				}
			}
			facts := Facts{
				GeneratedAt:  in.Facts.GeneratedAt,
				Build:        in.Facts.Build,
				Runtime:      in.Facts.Runtime,
				Capabilities: in.Facts.Capabilities,
				Embedded:     in.Facts.Embedded,
				Tasks:        in.Facts.Tasks,
			}
			got, err := Report(facts, operations, settings)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", name+".report.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				at := 0
				for at < len(got) && at < len(want) && got[at] == want[at] {
					at++
				}
				t.Fatalf("differs at %d:\n got %q\nwant %q", at, got[max(0, at-120):min(len(got), at+120)], want[max(0, at-120):min(len(want), at+120)])
			}
		})
	}
}

func TestReportRefusesWhatIsTooLarge(t *testing.T) {
	refused := func(err error) bool {
		var coded *failure.Error
		return errors.As(err, &coded) && coded.Kind() == failure.Refused && coded.Code() == CodeTooLarge
	}
	long := strings.Repeat("x", reportBytes)
	for name, operations := range map[string]*Operations{
		"without operations": nil,
		"beside operations":  {},
	} {
		if content, err := Report(Facts{GeneratedAt: long}, operations, Settings{}); content != nil || !refused(err) {
			t.Fatal(name, err)
		}
	}
	// The operations have their own, larger room.
	entries := make([]audit.Entry, 1000)
	for i := range entries {
		entries[i].Kind = strings.Repeat("k", 1000)
	}
	if content, err := Report(Facts{}, &Operations{Entries: entries}, Settings{}); err != nil || len(content) <= reportBytes {
		t.Fatal(len(content), err)
	}
	// A log that does not fit loses its oldest entries, not the report.
	for i := range entries {
		entries[i].Kind = strings.Repeat("k", totalBytes/len(entries))
	}
	content, err := Report(Facts{}, &Operations{Entries: entries}, Settings{})
	if err != nil || len(content) > totalBytes || !strings.Contains(string(content), `"omittedEntries": `) {
		t.Fatal(len(content), err)
	}
}

// A log at what retention keeps still makes a report: it holds the newest
// entries that fit and says how many it left out.
func TestALogAtRetentionsLimitStillMakesAReport(t *testing.T) {
	in := input(t, "verified")
	var line bytes.Buffer
	if err := json.Compact(&line, in.Log.Lines[len(in.Log.Lines)-1]); err != nil {
		t.Fatal(err)
	}
	entry, ok := audit.Stored(line.Bytes(), nil)
	if !ok {
		t.Fatal("line not stored")
	}
	entries := make([]audit.Entry, min(audit.Kept.Entries, int(audit.Kept.Bytes)/(line.Len()+1)))
	for n := range entries {
		entries[n] = entry
		entries[n].At = int64(n)
	}
	content, err := Report(Facts{}, &Operations{Entries: entries}, Settings{})
	if err != nil {
		t.Fatal(line.Len(), len(entries), err)
	}
	var report struct {
		Operations struct {
			OmittedEntries int
			Entries        []struct {
				At int
			}
		}
	}
	if err := json.Unmarshal(content, &report); err != nil {
		t.Fatal(err)
	}
	got := report.Operations
	if len(content) > totalBytes || len(got.Entries) < len(entries)/2 || got.OmittedEntries+len(got.Entries) != len(entries) ||
		got.Entries[len(got.Entries)-1].At != len(entries)-1 || got.Entries[0].At != got.OmittedEntries {
		t.Fatal(len(content), len(got.Entries), got.OmittedEntries, len(entries))
	}
}
