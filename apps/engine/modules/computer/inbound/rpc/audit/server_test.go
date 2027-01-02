package audit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/netgex/rpc"

	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	operationscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	system "github.com/legrch/farol/pkg/clock"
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

func (m *memory) AppendEntries(entries []audit.Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("disk full")
	}
	m.entries = append(m.entries, entries...)
	return nil
}
func (m *memory) PruneSegments() error { return nil }
func (m *memory) ReadEntries(repoport.ReadEntriesParams) audit.Read {
	m.mu.Lock()
	defer m.mu.Unlock()
	return audit.Read{Entries: append([]audit.Entry(nil), m.entries...)}
}
func (m *memory) FindMark([]string) *string             { return nil }
func (m *memory) ListLabels() []audit.Label             { return m.labels }
func (m *memory) SaveLabels(labels []audit.Label) error { m.labels = labels; return nil }
func (m *memory) SaveCounters(p repoport.SaveCountersParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counted = p.Counters
	return nil
}
func (m *memory) WriterName() string { return "owner" }
func (m *memory) NewID() string      { return "99999999-0000-4000-8000-000000000001" }

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1_790_000_000_000) }

func composed(store repoport.Audit) *auditcap.Capability {
	return auditcap.New(auditcap.Deps{
		Repository: store,
		Clock:      clock{},
		Limits:     audit.Kept,
		Gate:       &sync.Mutex{},
	})
}

// hurried are the timers of the system with other lengths for some waits.
type hurried struct {
	system.System
	mu      sync.Mutex
	instead map[time.Duration]time.Duration
	ticks   chan time.Time
}

// callBound is how long the log lets a call last.
const callBound = 10 * time.Second

const stalled = "OPERATION_LOG_STALLED"

func (h *hurried) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if other, ok := h.instead[d]; ok {
		d = other
	}
	return h.System.Timer(d)
}

// Ticker ticks as the test does.
func (h *hurried) Ticker(time.Duration) (<-chan time.Time, func()) { return h.ticks, func() {} }

func (h *hurried) bound(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.instead = map[time.Duration]time.Duration{callBound: d}
}

// opened is a log in its lifetime, on both kinds of pipe.
type opened struct {
	Pipes
	*hurried
}

// bound opens the listed procedures of one server.
func bound(t *testing.T, served *Server, procedures ...string) map[string]rpc.Method {
	t.Helper()
	methods, err := open(served, procedures...)
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// openedWith opens the methods as boot does.
func openedWith(t *testing.T, log *auditcap.Capability) opened {
	t.Helper()
	timers := &hurried{ticks: make(chan time.Time)}
	lifetime := operationscap.New(t.Context(), operationscap.Deps{
		Log:    log,
		Timers: timers,
		Gate:   &sync.Mutex{},
		Now:    clock{}.Now,
		Stored: true,
	})
	pipes, err := Open(lifetime)
	if err != nil {
		t.Fatal(err)
	}
	return opened{
		Pipes:   pipes,
		hurried: timers,
	}
}

func call(t *testing.T, methods map[string]envelope.Method, method, body string) (string, string, map[string]any) {
	t.Helper()
	handler, ok := methods[method]
	if !ok || !handler.Concurrent {
		t.Fatal("not a concurrent method", method)
	}
	out, err := handler.Handle(context.Background(), envelope.Request{
		RequestID: "r",
		Body:      []byte(body),
	})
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
	log := openedWith(t, composed(&memory{})).Host()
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

// settled is a log that answers every call at once.
type settled struct {
	Log
	drained bool
}

func (settled) Append(context.Context, string, []audit.Item, []byte) ([]string, bool, error) {
	return []string{"kept", "refused"}, false, nil
}
func (settled) Label(context.Context, bool, []audit.Label) ([]audit.Label, bool, error) {
	return []audit.Label{{WorkspaceID: "ws", Label: "<Docs>"}}, true, nil
}
func (settled) Notice(context.Context) (bool, error)                { return false, nil }
func (settled) Flush(context.Context, string, []byte) (bool, error) { return true, nil }
func (s settled) Drain(context.Context, string, []byte) (bool, bool, error) {
	return true, s.drained, nil
}
func (settled) Lookup(context.Context, audit.LookupQuery, func(context.Context) string) (string, string, string, error) {
	return audit.Found, "stage", "reason", nil
}

func TestEveryAnswerIsSpelledAsTheWireSpellsIt(t *testing.T) {
	methods := methods(bound(t, New(settled{}, true), computerv1connect.AuditServiceAppendProcedure, computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceNoticeProcedure, computerv1connect.AuditServiceFlushProcedure, computerv1connect.AuditServiceLookupProcedure), peer{})
	stage, reason := "stage", "reason"
	for _, tc := range []struct {
		method string
		body   string
		want   any
	}{
		{"operation.log.append", `{"writer":"w","entries":[]}`, wire.OperationLogAppendResponse{Entries: []string{"kept", "refused"}}},
		{"operation.log.labels", `{}`, wire.OperationLogLabelsResponse{
			Workspaces: []wire.OperationLogWorkspace{{
				Id:    "ws",
				Label: "<Docs>",
			}},
			Saved: true,
		}},
		{"operation.log.interrupted", `{}`, wire.OperationLogInterruptedResponse{}},
		{"operation.log.flush", `{"writer":"w","closing":false}`, wire.OperationLogFlushResponse{
			Saved:   true,
			Drained: true,
		}},
		{"operation.log.flush", `{"writer":"w","closing":true}`, wire.OperationLogFlushResponse{Saved: true}},
		{"operation.log.lookup", lookupBody, wire.OperationLogLookupResponse{
			Status: "found",
			Stage:  &stage,
			Reason: &reason,
		}},
	} {
		out, err := methods[tc.method].Handle(t.Context(), envelope.Request{Body: []byte(tc.body)})
		if err != nil || out.Status != "ok" || string(out.Data) != text(tc.want) {
			t.Error(tc.method, err, string(out.Data), text(tc.want))
		}
	}
}
