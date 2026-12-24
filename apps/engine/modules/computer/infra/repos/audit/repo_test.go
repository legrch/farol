//go:build darwin || linux

package audit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

type golden struct {
	Now    int64
	Labels []struct{ WorkspaceID, Label string }
	Files  map[string]string
}

func frozen(t *testing.T, name string) (golden, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	var whole struct{ Snapshot json.RawMessage }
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
	identities := map[string]string{}
	for _, each := range g.Labels {
		label, ok := audit.NewLabel(each.WorkspaceID, each.Label)
		if !ok {
			t.Fatal(each)
		}
		labels = append(labels, label)
		identities[audit.Identity(each.WorkspaceID)] = each.WorkspaceID
	}
	var entries []audit.Entry
	for _, line := range strings.Split(strings.TrimSuffix(segment, "\n"), "\n") {
		var in map[string]any
		if err := json.Unmarshal([]byte(line), &in); err != nil {
			t.Fatal(err)
		}
		target := in["target"].(map[string]any)
		var workspace *string
		if identity, ok := target["workspaceIdentity"].(string); ok {
			id := identities[identity]
			workspace = &id
		} else if _, ok := target["workspace"]; ok {
			id := "nope"
			workspace = &id
		}
		delete(target, "workspace")
		delete(target, "workspaceIdentity")
		raw, _ := json.Marshal(in)
		entry, ok := audit.Recorded(raw, workspace, labels)
		if !ok {
			t.Fatalf("refused %s", line)
		}
		entries = append(entries, entry)
	}
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(g.Now))
	if err := errors.Join(r.SaveLabels(labels), r.Append(entries), r.Prune()); err != nil {
		t.Fatal(err)
	}
	counters, ok := audit.ParseCounters([]byte(suffixed(g.Files, ".diagnostics.json")))
	if !ok || r.SaveCounters(r.Writer(), counters) != nil {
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
	return audit.Entry{ID: "00000000-0000-4000-8000-" + strings.Repeat("0", 11) + string(rune('0'+id%10)), At: at, Source: "You",
		Kind: "general.update", Outcome: "done", DurationMs: &ms}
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

func TestASegmentEndsAtItsSizeAndAtTheDay(t *testing.T) {
	directory := private(t)
	limits := audit.Kept
	limits.SegmentBytes = 200
	r := New(directory, limits, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start), entryAt(2, start), entryAt(3, start)}); err != nil {
		t.Fatal(err)
	}
	if got := len(segments(t, directory)); got != 2 {
		t.Fatal("by size", got)
	}
	if err := r.Append([]audit.Entry{entryAt(4, start+audit.Day.Milliseconds())}); err != nil {
		t.Fatal(err)
	}
	if got := len(segments(t, directory)); got != 3 {
		t.Fatal("by day", got)
	}
	if read := r.Read(nil); len(read.Entries) != 4 || read.Corrupt != 0 || read.Incomplete {
		t.Fatalf("%+v", read)
	}
}

func TestAFullDiskLosesTheBatchAndTheNextRecordStandsOnItsOwn(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	write := r.write
	r.write = func(file *os.File, data []byte) error {
		_ = write(file, data[:len(data)/2])
		return syscall.ENOSPC
	}
	if err := r.Append([]audit.Entry{entryAt(2, start)}); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	r.write = write
	if err := r.Append([]audit.Entry{entryAt(3, start)}); err != nil {
		t.Fatal(err)
	}
	if got := len(segments(t, directory)); got != 1 {
		t.Fatal("segments", got)
	}
	read := r.Read(nil)
	if len(read.Entries) != 2 || read.Corrupt != 1 || read.Incomplete {
		t.Fatalf("%+v", read)
	}
}

func TestARestartInTheMiddleOfASegmentKeepsItAndBeginsAnother(t *testing.T) {
	directory := private(t)
	first := New(directory, audit.Kept, clockAt(start))
	if err := first.Append([]audit.Entry{entryAt(1, start)}); err != nil {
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
	if err := second.Append([]audit.Entry{entryAt(2, start+1)}); err != nil {
		t.Fatal(err)
	}
	read := second.Read(nil)
	if len(segments(t, directory)) != 2 || len(read.Entries) != 2 || !read.Incomplete || read.Counters.WriteFailures != 1 || read.Corrupt != 0 {
		t.Fatalf("%+v", read)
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
		if err := errors.Join(writer.Append([]audit.Entry{entryAt(n, start+int64(n))}), writer.Prune()); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(one.SaveCounters(one.Writer(), audit.Counters{WriteFailures: 1}), two.SaveCounters(two.Writer(), audit.Counters{WriteFailures: 2})); err != nil {
		t.Fatal(err)
	}
	read := one.Read(nil, one.Writer())
	if len(segments(t, directory)) != 2 || len(read.Entries) != 4 || read.Counters.WriteFailures != 2 {
		t.Fatalf("%+v", read)
	}
}

// What a build reads of the rows a later one wrote under a kind it does not
// have: each is left out and counted, the rows around it and their segment stay.
func TestARowOfAKindThisBuildDoesNotHaveIsSkippedAlone(t *testing.T) {
	later := entryAt(2, start)
	later.Kind = "kind.of.a.later.build"
	r := New(private(t), audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start), later, entryAt(3, start)}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(); err != nil {
		t.Fatal(err)
	}
	read := r.Read(nil)
	if len(read.Entries) != 2 || read.Corrupt != 1 || read.Incomplete {
		t.Fatalf("%+v", read)
	}
}

func TestAnOpenedUpDirectoryOrALinkedFileIsNotTheLogs(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if read := r.Read(nil); read.Corrupt != 0 || len(read.Entries) != 0 {
		t.Fatalf("an absent directory: %+v", read)
	}
	if err := r.Append([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if r.Append([]audit.Entry{entryAt(2, start)}) == nil || r.Read(nil).Corrupt != 1 || r.Labels() != nil {
		t.Fatal("used an opened directory")
	}
	if err := errors.Join(os.Chmod(directory, 0o700), os.Link(segments(t, directory)[0], filepath.Join(t.TempDir(), "other"))); err != nil {
		t.Fatal(err)
	}
	if r.Append([]audit.Entry{entryAt(3, start)}) == nil || r.Read(nil).Corrupt != 1 {
		t.Fatal("used a linked file")
	}
}

func TestOnlyAWritersNameNamesDiagnostics(t *testing.T) {
	r := New(private(t), audit.Kept, clockAt(start))
	if r.SaveCounters("../x", audit.Counters{}) == nil {
		t.Fatal("named outside the directory")
	}
	if !audit.Writer(r.Writer()) || len(r.NewID()) != 36 || r.Append(nil) != nil {
		t.Fatal(r.Writer())
	}
}
