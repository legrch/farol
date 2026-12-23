package evidence

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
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
		Lines        []json.RawMessage
		Read, Writer audit.Counters
		Corrupt      int64
		Incomplete   bool
		Active       []string
	}
}

// The reports are byte for byte what the desktop's TypeScript wrote for the
// same log lines, settings and facts.
func TestReportIsTheRecordedFile(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "*.input.json"))
	if err != nil || len(inputs) != 8 {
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
				counters := in.Log.Read
				counters.Add(in.Log.Writer)
				operations = &Operations{Counters: counters, Corrupt: in.Log.Corrupt, Incomplete: in.Log.Incomplete, Active: in.Log.Active}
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
			facts := Facts{GeneratedAt: in.Facts.GeneratedAt, Build: in.Facts.Build, Runtime: in.Facts.Runtime,
				Capabilities: in.Facts.Capabilities, Embedded: in.Facts.Embedded, Tasks: in.Facts.Tasks}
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
	for name, operations := range map[string]*Operations{"without operations": nil, "beside operations": {}} {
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
	for i := range entries {
		entries[i].Kind = strings.Repeat("k", totalBytes/len(entries))
	}
	if content, err := Report(Facts{}, &Operations{Entries: entries}, Settings{}); content != nil || !refused(err) {
		t.Fatal(err)
	}
}
