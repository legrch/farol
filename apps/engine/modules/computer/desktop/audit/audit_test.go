package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	"github.com/legrch/farol/pkg/envelope"
)

const writer = "1790000000000-00000000-0000-4000-8000-000000000001"

type memory struct {
	mu      sync.Mutex
	entries []audit.Entry
	labels  []audit.Label
	// fail refuses every append; counted holds the log's own counters.
	fail    bool
	counted audit.Counters
}

func (m *memory) Append(entries []audit.Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("disk full")
	}
	m.entries = append(m.entries, entries...)
	return nil
}
func (m *memory) Prune() error { return nil }
func (m *memory) Read([]audit.Label, ...string) repo.AuditRead {
	m.mu.Lock()
	defer m.mu.Unlock()
	return repo.AuditRead{Entries: append([]audit.Entry(nil), m.entries...)}
}
func (m *memory) Mark(...string) (string, bool)         { return "", false }
func (m *memory) Labels() []audit.Label                 { return m.labels }
func (m *memory) SaveLabels(labels []audit.Label) error { m.labels = labels; return nil }
func (m *memory) SaveCounters(_ string, counters audit.Counters) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counted = counters
	return nil
}
func (m *memory) Writer() string { return "owner" }
func (m *memory) NewID() string  { return "99999999-0000-4000-8000-000000000001" }

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1_790_000_000_000) }

func composed(store repo.Audit) *service.Service {
	return service.New(service.Dependencies{Repository: store, Clock: clock{}, Limits: audit.Kept, Gate: &sync.Mutex{}})
}

func call(t *testing.T, methods map[string]envelope.Method, method, body string) (string, string, map[string]any) {
	t.Helper()
	handler, ok := methods[method]
	if !ok || !handler.Concurrent {
		t.Fatal("not a concurrent method", method)
	}
	out, err := handler.Handle(context.Background(), envelope.Request{RequestID: "r", Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]any{}
	if out.Data != nil && json.Unmarshal(out.Data, &data) != nil {
		t.Fatal(string(out.Data))
	}
	return out.Status, out.Code, data
}

const entry = `{"at":1790000000000,"source":"You","kind":"general.update","target":{},"durationMs":1,"stated":{"outcome":"done","code":null}}`

func text(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestAWriterAppendsAndReadsBackThroughThePipeMethods(t *testing.T) {
	log := New(composed(&memory{}), nil).Host()
	status, _, got := call(t, log, "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Project"}]}`)
	if status != "ok" || text(got) != `{"saved":true,"workspaces":[{"id":"ws","label":"Project"}]}` {
		t.Fatal(status, got)
	}
	if _, _, got = call(t, log, "operation.log.labels", `{}`); !strings.Contains(text(got), "Project") {
		t.Fatal("asking replaced the names", got)
	}
	status, _, got = call(t, log, "operation.log.append", `{"writer":"`+writer+`","entries":[{"workspaceId":"ws","event":`+entry+`},{"event":{}}]}`)
	if status != "ok" || text(got) != `{"entries":["kept","refused"],"saved":true}` {
		t.Fatal(status, got)
	}
	_, _, got = call(t, log, "operation.log.snapshot", `{"writer":"`+writer+`"}`)
	entries, _ := got["entries"].([]any)
	if len(entries) != 1 || got["readIncomplete"] != false || got["corruptLines"] != 0.0 || got["diagnostics"] == nil || got["next"] != nil {
		t.Fatal(got)
	}
	if target := entries[0].(map[string]any)["target"].(map[string]any); target["workspace"] != "Project" {
		t.Fatal(target)
	}
	revision, _ := got["revision"].(string)
	if _, _, same := call(t, log, "operation.log.snapshot", `{"writer":"`+writer+`","known":"`+revision+`"}`); same["unchanged"] != true || text(same["entries"]) != "[]" {
		t.Fatal(same)
	}
	if status, code, _ := call(t, log, "operation.log.snapshot", `{"writer":"w","cursor":"gone:1"}`); status != "refused" || code != "OPERATION_SNAPSHOT_EXPIRED" {
		t.Fatal(status, code)
	}
}

func TestEveryMethodIsClosedAndRefusedWithoutADirectory(t *testing.T) {
	log := New(composed(nil), nil)
	for side, methods := range map[string]map[string]envelope.Method{"host": log.Host(), "socket": log.Socket(envelope.Method{})} {
		want := []string{"operation.log.append", "operation.log.flush", "operation.log.labels", "operation.log.snapshot"}
		if side == "socket" {
			want[3] = "operation.log.lookup"
		} else {
			want = append(want, "operation.log.interrupted")
		}
		if got := slices.Sorted(maps.Keys(methods)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Fatal(side, got)
		}
		for name := range methods {
			body := `{"writer":"w"}`
			switch name {
			case "operation.log.append":
				body = `{"writer":"w","entries":[]}`
			case "operation.log.labels", "operation.log.interrupted":
				body = `{}`
			case "operation.log.lookup":
				body = lookupBody
			}
			if status, code, _ := call(t, methods, name, body); status != "refused" || code != "OPERATION_LOG_UNAVAILABLE" {
				t.Error(name, status, code)
			}
			if _, code, _ := call(t, methods, name, `{"unknown":1}`); code != "invalid_ingress_request" {
				t.Error(name, "open shape", code)
			}
		}
	}
}

func TestOnlyTheHostsClosingFlushEndsTheBackgroundWork(t *testing.T) {
	served := composed(&memory{})
	log := New(served, Run(context.Background(), served))
	stopped := func() bool {
		select {
		case <-log.Runner.done:
			return true
		default:
			return false
		}
	}
	for _, methods := range []map[string]envelope.Method{log.Host(), log.Socket(envelope.Method{})} {
		if _, _, got := call(t, methods, "operation.log.flush", `{"writer":"`+writer+`"}`); text(got) != `{"drained":true,"saved":true}` || stopped() {
			t.Fatal(got)
		}
	}
	closing := `{"writer":"` + writer + `","closing":true}`
	if _, _, got := call(t, log.Socket(envelope.Method{}), "operation.log.flush", closing); got["drained"] != true || stopped() {
		t.Fatal("an attached process stopped the work", got)
	}
	if _, _, got := call(t, log.Host(), "operation.log.flush", closing); got["drained"] != true || !stopped() {
		t.Fatal("still running", got)
	}
}

func TestClosingTheBackendEndsTheBackgroundWork(t *testing.T) {
	served := composed(&memory{})
	log := New(served, Run(context.Background(), served))
	log.Close()
	select {
	case <-log.Runner.done:
	default:
		t.Fatal("still running")
	}
	Log{}.Close()
}

func TestOnlyTheHostsClosingFlushBeginsTheCoresStop(t *testing.T) {
	store := &memory{}
	log := New(composed(store), nil)
	request := `{"writer":"` + writer + `"`
	entries := func() (phases []string) {
		store.mu.Lock()
		defer store.mu.Unlock()
		for _, each := range store.entries {
			phases = append(phases, each.Kind+" "+each.Lifecycle.Phase+" "+each.Outcome)
		}
		return phases
	}
	call(t, log.Socket(envelope.Method{}), "operation.log.flush", request+`,"closing":true}`)
	call(t, log.Host(), "operation.log.flush", request+`}`)
	log.Stopped(true)
	if got := entries(); got != nil {
		t.Fatal(got)
	}
	for range 2 {
		if status, code, _ := call(t, log.Host(), "operation.log.flush", request+`,"closing":true}`); status != "ok" {
			t.Fatal(status, code)
		}
	}
	log.Stopped(true)
	log.Stopped(false)
	if got := entries(); !slices.Equal(got, []string{"hub.stop started pending", "hub.stop observed done"}) {
		t.Fatal(got)
	}
}

func TestAStalledLogLeavesOnlyTheStartOfTheStop(t *testing.T) {
	store := blocked{memory: &memory{}, entered: make(chan struct{}, 4), release: make(chan struct{})}
	defer close(store.release)
	log := New(composed(store), nil)
	log.calls.bound = 50 * time.Millisecond
	if status, code, _ := call(t, log.Host(), "operation.log.flush", `{"writer":"`+writer+`","closing":true}`); status != "unknown" || code != stalled {
		t.Fatal(status, code)
	}
	began := time.Now()
	log.Stopped(true)
	if time.Since(began) > stoppedBound || len(store.entered) != 1 {
		t.Fatal("the stop waited for a stalled log")
	}
}

// ended is a process that has always ended.
type ended struct{}

func (ended) ProcessEnd(_ context.Context, reference audit.Reference) (audit.Fact, bool) {
	code := uint32(0)
	return audit.Fact{OperationID: reference.OperationID, BuildID: reference.BuildID, RuntimeID: reference.RuntimeID, ExitCode: &code,
		Facts: audit.Facts{RootWaited: true, OutputDrained: true, GroupCleanup: "confirmed", DescendantCleanup: "confirmed"}}, true
}

func TestOnlyTheHostAsksForTheNoticeOfAnInterruptedCommand(t *testing.T) {
	store := &memory{}
	log := New(composed(store), nil)
	for n, want := range []string{`{"recorded":true}`, `{"recorded":false}`} {
		if status, code, got := call(t, log.Host(), "operation.log.interrupted", `{}`); status != "ok" || text(got) != want {
			t.Fatal(n, status, code, got)
		}
	}
	if len(store.entries) != 1 || !audit.Noticed(store.entries) {
		t.Fatal(store.entries)
	}
	if _, told := log.Socket(envelope.Method{})["operation.log.interrupted"]; told {
		t.Fatal("an attached process may write the notice")
	}
}

func TestTheSocketReadsNamesAndNeverTellsThem(t *testing.T) {
	store := &memory{}
	log := New(composed(store), nil)
	names := `{"workspaces":[{"id":"ws","label":"Docs"}]}`
	if status, _, _ := call(t, log.Host(), "operation.log.labels", names); status != "ok" {
		t.Fatal(status)
	}
	socket := log.Socket(envelope.Method{})
	for _, told := range []string{`{"workspaces":[{"id":"ws","label":"Other"}]}`, `{"workspaces":[]}`} {
		if status, code, _ := call(t, socket, "operation.log.labels", told); status != "refused" || code != "invalid_ingress_request" {
			t.Fatal(told, status, code)
		}
	}
	_, _, got := call(t, socket, "operation.log.labels", `{}`)
	if text(got) != `{"saved":true,"workspaces":[{"id":"ws","label":"Docs"}]}` {
		t.Fatal(text(got))
	}
}

func TestAnEndIsObservedAfterThePublisherFlushedAndBeforeTheStop(t *testing.T) {
	store := &memory{}
	served := service.New(service.Dependencies{Repository: store, Ends: ended{}, Clock: clock{}, Limits: audit.Kept, Generation: "generation", Gate: &sync.Mutex{}})
	turn := make(chan struct{})
	log := New(served, start(context.Background(), time.Millisecond, func(ctx context.Context) {
		<-turn
		_, _ = served.Observe(ctx, service.ObserveCommand{})
	}))
	host, socket := log.Host(), log.Socket(envelope.Method{})
	request := `{"writer":"` + writer + `"`
	ok := func(methods map[string]envelope.Method, method, body string) {
		t.Helper()
		if status, code, _ := call(t, methods, method, body); status != "ok" {
			t.Fatal(method, status, code)
		}
	}
	ok(host, "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Docs"}]}`)
	// The publisher flushes and does not close: the work goes on.
	ok(host, "operation.log.flush", request+`}`)
	started := `{"at":1790000000000,"source":"ChatGPT","kind":"computer_shell_start","target":{},"durationMs":1,"stated":{"outcome":"unknown","code":"PROCESS_OUTCOME_UNKNOWN"},` +
		`"execution":{"operationRef":{"owner":"computer.process","operationId":"op","buildId":"build","runtimeId":"runtime","backendGeneration":"generation","binding":"requested"},"subjectRef":null,"requestedAt":1790000000000}}`
	if status, _, got := call(t, socket, "operation.log.append", request+`,"entries":[{"workspaceId":"ws","event":`+started+`}]}`); status != "ok" || text(got) != `{"entries":["kept"],"saved":true}` {
		t.Fatal(status, text(got))
	}
	turn <- struct{}{}
	close(turn)
	// The closing flush waits for the turn in progress.
	ok(host, "operation.log.flush", request+`,"closing":true}`)
	log.Close()
	log.Stopped(true)
	var got []string
	for _, each := range store.entries {
		got = append(got, each.Kind+" "+each.Outcome)
	}
	if !slices.Equal(got, []string{"computer_shell_start unknown", "computer.process.terminal done", "hub.stop pending", "hub.stop done"}) {
		t.Fatal(got)
	}
	if label := store.entries[0].Target.Workspace; label == nil || *label != "Docs" {
		t.Fatalf("%+v", store.entries[0].Target)
	}
}

func TestTheClosingFlushWaitsOnlyShortlyForTheBackgroundWork(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	var once sync.Once
	runner := start(context.Background(), time.Millisecond, func(context.Context) {
		once.Do(func() { close(entered) })
		<-release
	})
	<-entered
	log := New(composed(&memory{}), runner)
	began := time.Now()
	status, code, got := call(t, log.Host(), "operation.log.flush", `{"writer":"`+writer+`","closing":true}`)
	if status != "ok" || text(got) != `{"drained":false,"saved":true}` {
		t.Fatal(status, code, text(got))
	}
	if waited := time.Since(began); waited < closingBound || waited > closingBound+2*time.Second {
		t.Fatal(waited)
	}
}

func TestTheStopsOwnEntriesKeepTheLogWithinItsLimits(t *testing.T) {
	for _, limited := range []string{"entries", "bytes"} {
		t.Run(limited, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "operations")
			limits := audit.Kept
			// Each record has a segment of its own.
			limits.SegmentBytes = 1
			// Segments are ordered by their names' times where entries tie.
			var ticks atomic.Int64
			now := func() time.Time { return clock{}.Now().Add(time.Duration(ticks.Add(1)) * time.Millisecond) }
			on := func() Log {
				return New(service.New(service.Dependencies{Repository: auditrepo.New(directory, limits, now), Clock: clock{}, Limits: limits, Gate: &sync.Mutex{}}), nil)
			}
			appended := func(log Log) {
				for range 4 {
					if status, code, _ := call(t, log.Host(), "operation.log.append", `{"writer":"`+writer+`","entries":[{"event":`+entry+`}]}`); status != "ok" {
						t.Fatal(status, code)
					}
				}
			}
			appended(on())
			held := func() (size int64, records int, stops []string) {
				segments, err := filepath.Glob(filepath.Join(directory, "*.jsonl"))
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range segments {
					data, err := os.ReadFile(name)
					if err != nil {
						t.Fatal(err)
					}
					index, err := os.ReadFile(name + ".index.json")
					if err != nil || !bytes.Contains(index, []byte(`"count":1}`)) {
						t.Fatal("no current index", name, string(index), err)
					}
					size += int64(len(data) + len(index))
					records += bytes.Count(data, []byte{'\n'})
					if bytes.Contains(data, []byte(`"hub.stop"`)) {
						stops = append(stops, name)
					}
				}
				return size, records, stops
			}
			if limited == "entries" {
				limits.Entries = 4
			} else {
				limits.Bytes, _, _ = held()
			}
			log := on()
			if status, code, _ := call(t, log.Host(), "operation.log.flush", `{"writer":"`+writer+`","closing":true}`); status != "ok" {
				t.Fatal(status, code)
			}
			log.Close()
			log.Stopped(true)
			size, records, stops := held()
			if len(stops) != 2 {
				t.Fatal("stop entries", stops)
			}
			if limited == "entries" && records > limits.Entries || limited == "bytes" && size > limits.Bytes {
				t.Fatal(records, limits.Entries, size, limits.Bytes)
			}
		})
	}
}

// The identifier a writer sends for a row whose workspace it can no longer name.
func TestAnEmptyWorkspaceIdentifierNamesNoWorkspace(t *testing.T) {
	store := &memory{}
	log := New(composed(store), nil)
	host := log.Host()
	call(t, host, "operation.log.labels", `{"workspaces":[{"id":"ws","label":"Docs"}]}`)
	status, _, got := call(t, host, "operation.log.append", `{"writer":"`+writer+`","entries":[{"workspaceId":"","event":`+entry+`}]}`)
	if status != "ok" || text(got) != `{"entries":["kept"],"saved":true}` {
		t.Fatal(status, text(got))
	}
	if target := store.entries[0].Target; target.Workspace == nil || *target.Workspace == "Docs" || target.WorkspaceIdentity != nil {
		t.Fatalf("%+v", target)
	}
}
