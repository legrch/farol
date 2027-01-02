package log_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	operationscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/fake"
)

// journal is an operations directory in memory.
type journal struct {
	repoport.Audit
	kinds  []string
	labels []audit.Label
}

func (j *journal) AppendEntries(entries []audit.Entry) error {
	for _, entry := range entries {
		j.kinds = append(j.kinds, entry.Kind)
	}
	return nil
}
func (*journal) PruneSegments() error                           { return nil }
func (j *journal) ListLabels() []audit.Label                    { return j.labels }
func (j *journal) SaveLabels(labels []audit.Label) error        { j.labels = labels; return nil }
func (*journal) SaveCounters(repoport.SaveCountersParams) error { return nil }
func (*journal) WriterName() string                             { return "owner" }
func (*journal) NewID() string                                  { return "99999999-0000-4000-8000-000000000001" }

// The log as the launch opens it: only the desktop tells the names of the
// workspaces, and only its closing flush ends the log's work and begins the
// record of the stop.
func TestTheOperationsLogTellsTheDesktopFromAnAttachedProcess(t *testing.T) {
	store, timers := &journal{}, &fake.Timers{}
	log := operationscap.New(t.Context(), operationscap.Deps{
		Timers: timers,
		Gate:   &sync.Mutex{},
		Now:    time.Now,
		Stored: true,
		Log: auditcap.New(auditcap.Deps{
			Repository: store,
			Clock:      fake.Clock{At: time.UnixMilli(1_790_000_000_000)},
			Limits:     audit.Kept,
			Gate:       &sync.Mutex{},
		}),
	})
	pipes, err := auditrpc.Open(log)
	if err != nil {
		t.Fatal(err)
	}
	desktop, attached := pipes.Host(), pipes.SocketFor(identity.ChatGPT, nil)
	names := func(methods map[string]envelope.Method) string {
		return strings.Join(slices.Sorted(maps.Keys(methods)), " ")
	}
	if got := names(desktop); got != "operation.log.append operation.log.flush operation.log.interrupted operation.log.labels operation.log.snapshot" {
		t.Fatal(got)
	}
	if got := names(attached); got != "operation.log.append operation.log.flush operation.log.labels operation.log.lookup" {
		t.Fatal(got)
	}
	call := func(methods map[string]envelope.Method, method, body string) *envelope.Outcome {
		t.Helper()
		out, err := methods[method].Handle(context.Background(), envelope.Request{
			RequestID: "r",
			Body:      []byte(body),
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	const told, closing = `{"workspaces":[{"id":"ws","label":"Project"}]}`, `{"writer":"w","closing":true}`
	if out := call(desktop, "operation.log.labels", told); out.Status != "ok" || len(store.labels) != 1 {
		t.Fatal(out, store.labels)
	}
	for _, body := range []string{`{"workspaces":[{"id":"ws","label":"Other"}]}`, `{"workspaces":[]}`} {
		if out := call(attached, "operation.log.labels", body); out.Status == "ok" || len(store.labels) != 1 || store.labels[0].Label != "Project" {
			t.Fatal(body, out, store.labels)
		}
	}
	// The first timer asked for is the ticker of the log's work.
	if out := call(attached, "operation.log.flush", closing); out.Status != "ok" || timers.Stopped(0) || len(store.kinds) != 0 {
		t.Fatal(out, store.kinds)
	}
	if out := call(desktop, "operation.log.flush", closing); out.Status != "ok" || !timers.Stopped(0) || !slices.Equal(store.kinds, []string{"hub.stop"}) {
		t.Fatal(out, store.kinds)
	}
}
