package audit

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/modules/computer/app/services/audit"
	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/transport/desktop"
)

const writer = "1790000000000-00000000-0000-4000-8000-000000000001"

type memory struct {
	mu      sync.Mutex
	entries []audit.Entry
	labels  []audit.Label
}

func (m *memory) Append(entries []audit.Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries = append(m.entries, entries...)
	return nil
}
func (m *memory) Prune() error { return nil }
func (m *memory) Read([]audit.Label, ...string) repo.AuditRead {
	m.mu.Lock()
	defer m.mu.Unlock()
	return repo.AuditRead{Entries: append([]audit.Entry(nil), m.entries...)}
}
func (m *memory) Labels() []audit.Label                     { return m.labels }
func (m *memory) SaveLabels(labels []audit.Label) error     { m.labels = labels; return nil }
func (m *memory) SaveCounters(string, audit.Counters) error { return nil }
func (m *memory) Writer() string                            { return "owner" }
func (m *memory) NewID() string                             { return "99999999-0000-4000-8000-000000000001" }

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1_790_000_000_000) }

func composed(store repo.Audit) *service.Service {
	return service.New(service.Dependencies{Repository: store, Clock: clock{}, Limits: audit.Kept, Gate: &sync.Mutex{}})
}

func call(t *testing.T, methods map[string]desktop.Method, method, body string) (string, string, map[string]any) {
	t.Helper()
	handler, ok := methods[method]
	if !ok || !handler.Concurrent {
		t.Fatal("not a concurrent method", method)
	}
	out, err := handler.Handle(context.Background(), desktop.Request{RequestID: "r", Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]any{}
	if out.Data != nil && json.Unmarshal(out.Data, &data) != nil {
		t.Fatal(string(out.Data))
	}
	return out.Status, out.Code, data
}

const entry = `{"id":"00000000-0000-4000-8000-000000000001","at":1790000000000,"source":"You","kind":"general.update","target":{},"outcome":"done","code":null,"durationMs":1}`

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
	status, _, got = call(t, log, "operation.log.append", `{"writer":"`+writer+`","entries":[{"workspaceId":"ws","entry":`+entry+`},{"entry":{}}]}`)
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
	for side, methods := range map[string]map[string]desktop.Method{"host": log.Host(), "socket": log.Socket(desktop.Method{})} {
		want := []string{"operation.log.append", "operation.log.flush", "operation.log.labels", "operation.log.snapshot"}
		if side == "socket" {
			want[3] = "operation.log.lookup"
		}
		if got := slices.Sorted(maps.Keys(methods)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Fatal(side, got)
		}
		for name := range methods {
			body := `{"writer":"w"}`
			switch name {
			case "operation.log.append":
				body = `{"writer":"w","entries":[]}`
			case "operation.log.labels":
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
	for _, methods := range []map[string]desktop.Method{log.Host(), log.Socket(desktop.Method{})} {
		if _, _, got := call(t, methods, "operation.log.flush", `{"writer":"`+writer+`"}`); text(got) != `{"drained":true,"saved":true}` || stopped() {
			t.Fatal(got)
		}
	}
	closing := `{"writer":"` + writer + `","closing":true}`
	if _, _, got := call(t, log.Socket(desktop.Method{}), "operation.log.flush", closing); got["drained"] != true || stopped() {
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
	call(t, log.Socket(desktop.Method{}), "operation.log.flush", request+`,"closing":true}`)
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
