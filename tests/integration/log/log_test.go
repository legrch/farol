// The rows of the operations log about the connector, in the real log. The Go
// writer makes them, and so does the log owner from what the desktop reports:
// tests/fixtures/connector-log-cases.json holds the rows as the desktop once
// wrote them, and tests/fixtures/connector-log-reports.json what it reports now,
// recorded by tests/integration/connector-log-cases.test.ts.
package log_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	files "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	"github.com/legrch/farol/pkg/fake"
)

type row struct {
	Source  string  `json:"source"`
	Kind    string  `json:"kind"`
	Outcome string  `json:"outcome"`
	Code    *string `json:"code"`
	Phase   *string `json:"phase"`
}

type recorded struct {
	Name      string `json:"name"`
	Operation *struct {
		Source string `json:"source"`
		Kind   string `json:"kind"`
	} `json:"operation"`
	End *struct {
		Code string `json:"code"`
		Lost bool   `json:"lost"`
	} `json:"end"`
	Samples []struct {
		Runtime string `json:"runtime"`
		State   string `json:"state"`
	} `json:"samples"`
	Rows []row `json:"rows"`
}

type clock func() time.Time

func (c clock) Now() time.Time { return c() }

// reportedAt is the time every recorded report carries.
func reportedAt() time.Time { return time.UnixMilli(1_792_670_400_000) }

// cases is the recorded rows with their names.
func cases(t *testing.T) []recorded {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/connector-log-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Schema string     `json:"schema"`
		Cases  []recorded `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil || fixture.Schema != "farol.connector-log-cases/1" || len(fixture.Cases) == 0 {
		t.Fatal(fixture.Schema, len(fixture.Cases), err)
	}
	return fixture.Cases
}

// opened is the log over real files at the time now tells, which its retention
// measures rows against.
func opened(t *testing.T, now clock) (*app.Service, *files.Repository) {
	t.Helper()
	repository := files.New(filepath.Join(t.TempDir(), "operations"), audit.Kept, now)
	return app.New(app.Dependencies{Repository: repository, Clock: now, Limits: audit.Kept,
		Generation: "generation", Gate: &sync.Mutex{}}), repository
}

// same compares what the log holds with the recorded rows.
func same(t *testing.T, repository *files.Repository, want []row) {
	t.Helper()
	var written []row
	for _, entry := range repository.Read(nil).Entries {
		found := row{Source: entry.Source, Kind: entry.Kind, Outcome: entry.Outcome, Code: entry.Code}
		if entry.Lifecycle != nil {
			found.Phase = &entry.Lifecycle.Phase
		}
		written = append(written, found)
	}
	if !reflect.DeepEqual(written, want) {
		got, _ := json.Marshal(written)
		recorded, _ := json.Marshal(want)
		t.Fatalf("rows\n got %s\nwant %s", got, recorded)
	}
}

func TestTheRowsAreThoseTheDesktopWrote(t *testing.T) {
	for _, each := range cases(t) {
		t.Run(each.Name, func(t *testing.T) {
			log, repository := opened(t, time.Now)
			lifetime := app.Open(t.Context(), app.LifetimeDependencies{Log: log, Timers: &fake.Timers{}, Gate: &sync.Mutex{}})
			rows := app.NewConnectors(lifetime, &sync.Mutex{}, repository.NewID, time.Now)
			ctx := context.Background()
			if each.Operation != nil {
				ended := rows.Begin(ctx, capability.ConnectorOperation{Kind: each.Operation.Kind, Source: each.Operation.Source})
				ended(ctx, capability.ConnectorEnd{Code: each.End.Code, Lost: each.End.Lost})
			}
			for _, sample := range each.Samples {
				rows.Sampled(ctx, capability.ConnectorSample{Runtime: sample.Runtime, State: sample.State})
			}
			same(t, repository, each.Rows)
		})
	}
}

func TestTheDesktopsReportsMakeTheSameRows(t *testing.T) {
	raw, err := os.ReadFile("../../fixtures/connector-log-reports.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Schema string `json:"schema"`
		Cases  []struct {
			Name    string            `json:"name"`
			Reports []json.RawMessage `json:"reports"`
		} `json:"cases"`
	}
	want := cases(t)
	if err := json.Unmarshal(raw, &fixture); err != nil || fixture.Schema != "farol.connector-log-reports/1" || len(fixture.Cases) != len(want) {
		t.Fatal(fixture.Schema, len(fixture.Cases), len(want), err)
	}
	for n, each := range fixture.Cases {
		t.Run(each.Name, func(t *testing.T) {
			if each.Name != want[n].Name {
				t.Fatal("another case:", want[n].Name)
			}
			log, repository := opened(t, reportedAt)
			command := app.AppendCommand{}
			for _, report := range each.Reports {
				command.Items = append(command.Items, app.Item{Event: report})
			}
			if _, err := log.Append(context.Background(), command); err != nil {
				t.Fatal(err)
			}
			same(t, repository, want[n].Rows)
		})
	}
}

// counted is the log on disk, counting how often it is read.
type counted struct {
	*files.Repository
	reads int
}

func (c *counted) Read(labels []audit.Label, exclude ...string) repo.AuditRead {
	c.reads++
	return c.Repository.Read(labels, exclude...)
}

// Whatever changes what the log answers - this core, another writer, the
// filesystem or the passage of time - reaches the next answer, and a log that
// read whole and did not change is answered without a read.
func TestEveryChangeOfTheLogChangesTheAnswer(t *testing.T) {
	now := reportedAt()
	tell := clock(func() time.Time { return now })
	directory := filepath.Join(t.TempDir(), "operations")
	store := &counted{Repository: files.New(directory, audit.Kept, tell)}
	log := app.New(app.Dependencies{Repository: store, Clock: tell, Limits: audit.Kept,
		Generation: "generation", Gate: &sync.Mutex{}})
	other := files.New(directory, audit.Kept, tell)
	ctx := context.Background()
	must := func(failures ...error) {
		t.Helper()
		if err := errors.Join(failures...); err != nil {
			t.Fatal(err)
		}
	}
	appended := func() {
		event, err := json.Marshal(map[string]any{"at": now.UnixMilli(), "source": "You", "kind": "general.update",
			"target": map[string]any{}, "durationMs": 1, "stated": map[string]any{"outcome": "done", "code": nil}})
		must(err)
		result, err := log.Append(ctx, app.AppendCommand{Items: []app.Item{{Event: event}}})
		must(err)
		if result.Entries[0] != app.Kept {
			t.Fatal(result.Entries)
		}
	}
	// segment is the nth segment in the order of writing; the first is the
	// one this core appends to.
	segment := func(n int) string {
		found, err := filepath.Glob(filepath.Join(directory, "*.jsonl"))
		must(err)
		if len(found) <= n {
			t.Fatal("segments", found)
		}
		return found[n]
	}
	var revision string
	ask := func() (*app.SnapshotResult, int) {
		t.Helper()
		before := store.reads
		result, err := log.Snapshot(ctx, app.SnapshotQuery{Known: revision})
		must(err)
		return result, store.reads - before
	}
	step := func(name string, settles bool, change func()) {
		t.Helper()
		now = now.Add(time.Millisecond)
		change()
		got, reads := ask()
		if got.Unchanged || got.Revision == revision || reads != 1 {
			t.Fatal(name, "not seen", got.Unchanged, reads)
		}
		revision = got.Revision
		cost := 1
		if settles {
			cost = 0
		}
		if again, reads := ask(); !again.Unchanged || reads != cost {
			t.Fatal(name, "asked again", again.Unchanged, reads)
		}
	}
	step("an empty log", true, func() {})
	step("an append", true, appended)
	step("another writer's append", true, func() {
		entry := other.Read(nil).Entries[0]
		entry.ID, entry.At = other.NewID(), now.UnixMilli()
		must(other.Append([]audit.Entry{entry}))
	})
	for _, dropped := range []int64{1, 2} {
		step("another writer's counts", true, func() {
			must(other.SaveCounters(other.Writer(), audit.Counters{DroppedEntries: dropped}))
		})
	}
	step("a segment opened up", false, func() { must(os.Chmod(segment(1), 0o644)) })
	step("a segment private again", true, func() { must(os.Chmod(segment(1), 0o600)) })
	step("a line changed in place", true, func() {
		data, err := os.ReadFile(segment(1))
		must(err)
		changed := bytes.Replace(data, []byte(`"outcome":"done"`), []byte(`"outcome":"gone"`), 1)
		if bytes.Equal(changed, data) || len(changed) != len(data) {
			t.Fatal("nothing changed", string(data))
		}
		then := now.Add(-time.Hour)
		must(os.WriteFile(segment(1), changed, 0o600), os.Chtimes(segment(1), then, then))
	})
	step("a torn line", false, func() {
		file, err := os.OpenFile(segment(0), os.O_APPEND|os.O_WRONLY, 0o600)
		must(err)
		_, err = file.WriteString(`{"id":`)
		// Written now, so that it may still be an append in flight.
		must(err, file.Close(), os.Chtimes(segment(0), now, now))
	})
	// Nothing touches the file: a minute later the same bytes are damage.
	step("a torn line left alone", true, func() { now = now.Add(2 * time.Minute) })
	step("a repaired line", true, appended)
	step("a rotation", true, func() {
		now = now.Add(audit.Day)
		appended()
	})
	step("a segment gone", true, func() { must(os.Remove(segment(1))) })
	step("the directory opened up", false, func() { must(os.Chmod(directory, 0o755)) })
	// The log is again as it was read before the directory was opened up, so
	// that read still stands for it.
	must(os.Chmod(directory, 0o700))
	got, reads := ask()
	if got.Unchanged || got.Revision == revision || reads != 0 {
		t.Fatal("the directory private again", got.Unchanged, reads)
	}
	revision = got.Revision
	step("a retention sweep", true, func() {
		small := audit.Kept
		small.Bytes = 1
		must(files.New(directory, small, tell).Prune())
	})
	step("an append after the sweep", true, appended)
	step("another writer's counts gone", true, func() {
		must(os.Remove(filepath.Join(directory, other.Writer()+".diagnostics.json")))
	})
	// The files are the same before and after: only the time says so.
	step("entries aging out", true, func() { now = now.Add(31 * audit.Day) })
}
