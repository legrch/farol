package audit

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

const writer = "1790000000000-00000000-0000-4000-8000-000000000001"

var start = time.UnixMilli(1_790_000_000_000)

// memory is the log in memory, with the failures a disk has.
type memory struct {
	writer     string
	entries    []audit.Entry
	labels     []audit.Label
	counters   map[string]audit.Counters
	excluded   []string
	named      []audit.Label
	incomplete bool
	corrupt    int64
	reads      int
	// state is what Mark tells; without one nothing can be told. during runs
	// while the log is read.
	state     string
	during    func()
	undamaged map[string]bool
	appends   int
	saves     int
	pruned    int
	ids       int
	// fail refuses an append; lose stores it and reports a failure; hide stores
	// nothing and reports success.
	fail, lose, hide, failPrune, failSave bool
}

func (m *memory) Append(entries []audit.Entry) error {
	m.appends++
	switch {
	case m.fail:
		return errors.New("disk full")
	case m.hide:
		return nil
	}
	m.entries = append(m.entries, entries...)
	if m.lose {
		return errors.New("lost after the write")
	}
	return nil
}

func (m *memory) Prune() error {
	m.pruned++
	if m.failPrune {
		return errors.New("prune")
	}
	return nil
}

func (m *memory) Read(labels []audit.Label, exclude ...string) repo.AuditRead {
	m.named, m.excluded, m.reads = labels, exclude, m.reads+1
	if m.during != nil {
		m.during()
	}
	read := repo.AuditRead{Entries: slices.Clone(m.entries), Corrupt: m.corrupt, Incomplete: m.incomplete, Undamaged: m.undamaged}
	if !m.incomplete {
		read.Until = start.Add(audit.Day).UnixMilli()
	}
	for name, counters := range m.counters {
		if !slices.Contains(exclude, name) {
			read.Counters.Add(counters)
		}
	}
	return read
}

func (m *memory) Mark(...string) (string, bool) { return m.state, m.state != "" }

func (m *memory) Labels() []audit.Label { return m.labels }

func (m *memory) SaveLabels(labels []audit.Label) error {
	if m.failSave {
		return errors.New("labels")
	}
	m.labels = labels
	return nil
}

func (m *memory) SaveCounters(name string, counters audit.Counters) error {
	m.saves++
	if m.failSave {
		return errors.New("counters")
	}
	if m.counters == nil {
		m.counters = map[string]audit.Counters{}
	}
	m.counters[name] = counters
	return nil
}

// Writer is "owner" until a test starts a later process over the same files.
func (m *memory) Writer() string {
	if m.writer != "" {
		return m.writer
	}
	return "owner"
}

func (m *memory) NewID() string {
	m.ids++
	text := strconv.Itoa(m.ids)
	return "99999999-0000-4000-8000-" + strings.Repeat("0", 12-len(text)) + text
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func composed(t *testing.T) (*Service, *memory, *clock) {
	t.Helper()
	store, now := &memory{}, &clock{start}
	return New(Dependencies{Repository: store, Clock: now, Limits: audit.Kept, Generation: "generation", Gate: &sync.Mutex{}}), store, now
}

// entry is one event of a sender, stating how its operation ended. change sets
// members of the row it describes.
func entry(t *testing.T, id int, change map[string]any) []byte {
	t.Helper()
	in := map[string]any{"at": start.UnixMilli() + int64(id), "source": "You", "kind": "general.update", "target": map[string]any{}, "durationMs": 1}
	stated, execution := map[string]any{"outcome": "done", "code": nil}, map[string]any{"requestedAt": start.UnixMilli()}
	for key, value := range change {
		switch key {
		case "outcome", "code":
			stated[key] = value
		case "operationRef", "subjectRef":
			execution[key] = value
			in["execution"] = execution
		default:
			in[key] = value
		}
	}
	in["stated"] = stated
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func appended(t *testing.T, s *Service, entries ...[]byte) []string {
	t.Helper()
	command := AppendCommand{Writer: writer}
	for _, each := range entries {
		command.Items = append(command.Items, Item{Event: each})
	}
	result, err := s.Append(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result.Entries
}

func TestALaunchWithoutADirectoryRefusesEveryCall(t *testing.T) {
	s := New(Dependencies{Clock: &clock{start}, Gate: &sync.Mutex{}})
	ctx := context.Background()
	_, a := s.Append(ctx, AppendCommand{})
	_, b := s.Label(ctx, LabelCommand{})
	_, c := s.Flush(ctx, FlushCommand{})
	_, d := s.Snapshot(ctx, SnapshotQuery{})
	_, e := s.Lookup(ctx, LookupQuery{})
	_, f := s.Observe(ctx, ObserveCommand{})
	_, g := s.Stop(ctx, StopCommand{})
	_, h := s.Stopped(ctx, StoppedCommand{})
	_, i := s.Retained(ctx, RetainedQuery{})
	for n, err := range []error{a, b, c, d, e, f, g, h, i} {
		if !errors.Is(err, ErrUnavailable) {
			t.Error(n, err)
		}
	}
}

func TestACanceledCallStartsNothing(t *testing.T) {
	s, store, _ := composed(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Append(ctx, AppendCommand{Items: []Item{{Event: entry(t, 1, nil)}}}); err == nil || store.appends != 0 {
		t.Fatal(err, store.appends)
	}
}
