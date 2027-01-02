//go:build darwin || linux

package audit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

type golden struct {
	Now    int64
	Labels []struct {
		WorkspaceID string
		Label       string
	}
	Files map[string]string
}

func frozen(t *testing.T, name string) (golden, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	var whole struct {
		Snapshot json.RawMessage
	}
	if json.Unmarshal(raw, &g) != nil || json.Unmarshal(raw, &whole) != nil || len(g.Files) == 0 {
		t.Fatal("golden")
	}
	return g, whole.Snapshot
}

func suffixed(files map[string]string, suffix string) string {
	for name, text := range files {
		if strings.HasSuffix(name, suffix) {
			return text
		}
	}
	return ""
}

func clockAt(ms int64) func() time.Time { return func() time.Time { return time.UnixMilli(ms) } }

func private(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "operations")
}

// named returns the one file of a kind in the directory.
func named(t *testing.T, directory, suffix string) []byte {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(directory, "*"+suffix))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	info, err := os.Stat(found[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
	data, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestTheNewWriterStoresTheBytesTheOldOneDid(t *testing.T) {
	g, _ := frozen(t, "written.json")
	segment := suffixed(g.Files, ".jsonl")
	var labels []audit.Label
	for _, each := range g.Labels {
		label, ok := audit.NewLabel(each.WorkspaceID, each.Label)
		if !ok {
			t.Fatal(each)
		}
		labels = append(labels, label)
	}
	var entries []audit.Entry
	for _, line := range strings.Split(strings.TrimSuffix(segment, "\n"), "\n") {
		entry, ok := audit.Stored([]byte(line), labels)
		if !ok {
			t.Fatalf("refused %s", line)
		}
		entries = append(entries, entry)
	}
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(g.Now))
	if err := errors.Join(r.SaveLabels(labels), r.AppendEntries(entries), r.PruneSegments()); err != nil {
		t.Fatal(err)
	}
	counters, ok := audit.ParseCounters([]byte(suffixed(g.Files, ".diagnostics.json")))
	if !ok || r.SaveCounters(repoport.SaveCountersParams{
		Writer:   r.WriterName(),
		Counters: counters,
	}) != nil {
		t.Fatal("counters")
	}
	for suffix, want := range map[string]string{
		".jsonl":                segment,
		".jsonl.index.json":     suffixed(g.Files, ".jsonl.index.json"),
		"workspace-labels.json": g.Files["workspace-labels.json"],
		".diagnostics.json":     suffixed(g.Files, ".diagnostics.json"),
	} {
		if got := string(named(t, directory, suffix)); got != want {
			t.Errorf("%s differs:\n%s\n%s", suffix, got, want)
		}
	}
	if found, _ := filepath.Glob(filepath.Join(directory, "*.tmp")); len(found) != 0 {
		t.Error("left a temporary file")
	}
}

func entryAt(id int, at int64) audit.Entry {
	ms := int64(1)
	return audit.Entry{
		ID:         "00000000-0000-4000-8000-" + strings.Repeat("0", 11) + string(rune('0'+id%10)),
		At:         at,
		Source:     "You",
		Kind:       "general.update",
		Outcome:    "done",
		DurationMs: &ms,
	}
}

const start = int64(1_790_000_000_000)

func segments(t *testing.T, directory string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(directory, "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(found)
	return found
}

func TestOnlyAWritersNameNamesDiagnostics(t *testing.T) {
	r := New(private(t), audit.Kept, clockAt(start))
	if r.SaveCounters(repoport.SaveCountersParams{
		Writer:   "../x",
		Counters: audit.Counters{},
	}) == nil {
		t.Fatal("named outside the directory")
	}
	if !audit.Writer(r.WriterName()) || len(r.NewID()) != 36 || r.AppendEntries(nil) != nil {
		t.Fatal(r.WriterName())
	}
}

func TestTwoWritersShareTheDirectory(t *testing.T) {
	directory := private(t)
	one, two := New(directory, audit.Kept, clockAt(start)), New(directory, audit.Kept, clockAt(start))
	for n := range 4 {
		writer := one
		if n%2 == 1 {
			writer = two
		}
		if err := errors.Join(writer.AppendEntries([]audit.Entry{entryAt(n, start+int64(n))}), writer.PruneSegments()); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(one.SaveCounters(repoport.SaveCountersParams{
		Writer:   one.WriterName(),
		Counters: audit.Counters{WriteFailures: 1},
	}), two.SaveCounters(repoport.SaveCountersParams{
		Writer:   two.WriterName(),
		Counters: audit.Counters{WriteFailures: 2},
	})); err != nil {
		t.Fatal(err)
	}
	read := one.ReadEntries(repoport.ReadEntriesParams{
		Labels:  nil,
		Exclude: []string{one.WriterName()},
	})
	if len(segments(t, directory)) != 2 || len(read.Entries) != 4 || read.Counters.WriteFailures != 2 {
		t.Fatalf("%+v", read)
	}
}

func TestTheDiagnosticsFileKeepsItsBytes(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	for want, counters := range map[string]audit.Counters{
		`{"unmappedCodes":0,"rejectedMetadata":0,"recentRejections":[],"writeFailures":0,"droppedEntries":0,"unrecordedUncertainEntries":0}`: {},
		`{"unmappedCodes":1,"rejectedMetadata":2,"recentRejections":[{"kind":"<a>&\u2028","issues":[{"path":"(root)","code":"custom"}]},{"kind":"","issues":[]},{"kind":"b","issues":null}],"writeFailures":3,"droppedEntries":4,"unrecordedUncertainEntries":-5}`: {
			UnmappedCodes:    1,
			RejectedMetadata: 2,
			RecentRejections: []audit.Rejection{
				{
					Kind: "<a>&\u2028",
					Issues: []audit.Issue{{
						Path: "(root)",
						Code: "custom",
					}},
				},
				{
					Kind:   "",
					Issues: []audit.Issue{},
				},
				{
					Kind:   "b",
					Issues: nil,
				},
			},
			WriteFailures:              3,
			DroppedEntries:             4,
			UnrecordedUncertainEntries: -5,
		},
	} {
		if err := r.SaveCounters(repoport.SaveCountersParams{
			Writer:   r.WriterName(),
			Counters: counters,
		}); err != nil {
			t.Fatal(err)
		}
		if got := string(named(t, directory, ".diagnostics.json")); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
