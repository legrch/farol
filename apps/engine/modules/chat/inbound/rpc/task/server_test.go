package task

import (
	"context"
	"encoding/json"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/preview"
	saved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	savedwire "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/conversation"
	ledgerwire "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	savedrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/conversation"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	stagingrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/staging"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
	// The facts as the desktop sends them.
	wired = `{"buildId":"build","settings":{"reviewRequired":false,` +
		`"account":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","accountBuildId":"build",` +
		`"computerGeneration":"3","verifiedWorkspaceId":"w","verifiedGeneration":"3",` +
		`"workspaces":[{"workspaceId":"w","identified":true}]}}`
)

var ctx = context.Background()

type silent struct{}

func (silent) Observe(context.Context) (bool, <-chan struct{}, error) {
	return false, make(chan struct{}), nil
}

func (silent) Println(...any) {}

// shared is the ledger as boot wires it to the task.
type shared struct{ ledger *ledger.Service }

func (s shared) Prepare(ctx context.Context, id string) error {
	_, err := s.ledger.Prepare(ctx, ledger.PrepareCommand{ID: id, Kind: operation.Attachment})
	return err
}

func (s shared) Intent(ctx context.Context, id string) (bool, error) {
	got, err := s.ledger.Intent(ctx, ledger.IntentCommand{ID: id})
	if err != nil {
		return false, err
	}
	return got.Granted, nil
}

func (s shared) Discard(ctx context.Context, id string) error {
	_, err := s.ledger.Discard(ctx, ledger.DiscardCommand{ID: id})
	return err
}

func (s shared) Retain(ctx context.Context, id string, result operation.Result) (operation.Record, error) {
	got, err := s.ledger.Retain(ctx, ledger.RetainCommand{ID: id, Result: result})
	if err != nil {
		return operation.Record{}, err
	}
	return got.Record, nil
}

func (s shared) Read(ctx context.Context) (operation.Record, bool, error) {
	got, err := s.ledger.Read(ctx, ledger.ReadQuery{})
	if err != nil {
		return operation.Record{}, false, err
	}
	return got.Record, got.Found, nil
}

func (s shared) Dismiss(ctx context.Context) (string, error) {
	got, err := s.ledger.Dismiss(ctx, ledger.DismissCommand{})
	if err != nil {
		return "", err
	}
	return got.Dismissed, nil
}

// kept is the owner of the saved conversation as boot wires it to the task.
type kept struct{ saved *saved.Service }

func (k kept) Retain(ctx context.Context, id string, outcome conversation.Outcome, page conversation.Shown) (conversation.Known, error) {
	got, err := k.saved.Retain(ctx, saved.RetainCommand{OperationID: id, Outcome: outcome, Routed: page.Routed, Address: page.Address})
	if err != nil {
		return conversation.Known{}, err
	}
	return got.Known, nil
}

// later is a clock that a test moves.
type later struct {
	clock.System
	by time.Duration
}

func (l *later) Now() time.Time { return l.System.Now().Add(l.by) }

// served are the methods over prepared, opened as boot does.
func served(t *testing.T, prepared *service.Service) map[string]envelope.Method {
	t.Helper()
	mapping := Mapping{Record: ledgerwire.Message, Saved: savedwire.Message}
	server := connect.NewServer()
	New(prepared, mapping).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.TaskServiceRecoverProcedure, chatv1connect.TaskServiceCurrentProcedure,
		chatv1connect.TaskServicePrepareProcedure, chatv1connect.TaskServiceSubmitProcedure,
		chatv1connect.TaskServiceFinishProcedure, chatv1connect.TaskServiceCancelProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// host drives the methods as the server does, over the real ledger and staging
// of a temporary state directory. A second host over one directory is the next
// core.
type host struct {
	t       *testing.T
	state   string
	clock   *later
	ledger  *ledger.Service
	methods map[string]envelope.Method
}

func private(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

// started is a core whose ledger was recovered, as the desktop does first. It
// is not fresh: it takes over what an earlier process left.
func started(t *testing.T, state string) host {
	t.Helper()
	return starting(t, state, false)
}

// starting is started, fresh as every start of the product is.
func starting(t *testing.T, state string, fresh bool) host {
	t.Helper()
	records, err := operationrepo.New(state)
	if err != nil {
		t.Fatal(err)
	}
	held, err := lease.NewAdmission(state, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := ledger.New(ledger.Dependencies{SaveObservation: savedObservation, Gate: &sync.Mutex{}, Records: records, Lease: held, Clock: clock.System{}, Log: silent{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Recover(ctx, ledger.RecoverCommand{Fresh: fresh}); err != nil {
		t.Fatal(err)
	}
	copies, err := stagingrepo.New(state)
	if err != nil {
		t.Fatal(err)
	}
	saves, err := savedrepo.New(state)
	if err != nil {
		t.Fatal(err)
	}
	conversations, err := saved.New(saved.Dependencies{
		Previews: preview.New(&sync.Mutex{}),
		Settings: silent{}, Gate: &sync.Mutex{}, Records: saves, Shared: shared{owner}, Clock: clock.System{}, Log: silent{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conversations.Recover(ctx, saved.RecoverCommand{}); err != nil {
		t.Fatal(err)
	}
	moved := &later{}
	prepared, err := service.New(service.Dependencies{Gate: &sync.Mutex{}, Ledger: shared{owner}, Saved: kept{conversations}, Files: copies, Clock: moved, Log: silent{}})
	if err != nil {
		t.Fatal(err)
	}
	return host{t: t, state: state, clock: moved, ledger: owner, methods: served(t, prepared)}
}

// send carries the operation identity an effect needs and a read must not have.
func (h host) send(method, body string) *envelope.Outcome {
	h.t.Helper()
	id := "operation"
	if method == "chat.task.current" {
		id = ""
	}
	outcome, err := h.methods[method].Handle(ctx, envelope.Request{Body: []byte(body), OperationID: id})
	if err != nil {
		h.t.Fatal(err)
	}
	return outcome
}

// ok decodes a done answer, which must have its closed wire shape.
func (h host) ok(method, body, shape string, into any) {
	h.t.Helper()
	outcome := h.send(method, body)
	if outcome.Status != "ok" {
		h.t.Fatal(method, outcome.Status, outcome.Code)
	}
	if err := wire.Validate(shape, outcome.Data); err != nil {
		h.t.Fatal(method, err, string(outcome.Data))
	}
	if err := json.Unmarshal(outcome.Data, into); err != nil {
		h.t.Fatal(err)
	}
}

// failed expects an answer that was not done, with its class and code.
func (h host) failed(method, body, status, code string) {
	h.t.Helper()
	outcome := h.send(method, body)
	if outcome.Status != status || outcome.Code != code || outcome.Data != nil {
		h.t.Fatal(method, outcome.Status, outcome.Code, string(outcome.Data))
	}
}

func (h host) record() operation.Record {
	h.t.Helper()
	read, err := h.ledger.Read(ctx, ledger.ReadQuery{})
	if err != nil {
		h.t.Fatal(err)
	}
	return read.Record
}

// picked is a file the owner could select.
func picked(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func preparation(id, path string) string {
	quoted, _ := json.Marshal(path)
	return `{"operationId":"` + id + `","kind":"attachment","facts":` + wired + `,"paths":[{"path":` + string(quoted) + `}]}`
}

func key(id string) string {
	return `{"operationId":"` + id + `","saved":true,"facts":` + wired + `}`
}

func (h host) prepared(id string) wire.ChatTaskPrepared {
	h.t.Helper()
	var answer wire.ChatTaskPrepared
	h.ok("chat.task.prepare", preparation(id, picked(h.t, "private")), "ChatTaskPrepared", &answer)
	return answer
}

func (h host) submitted(id string) wire.ChatTaskSubmitted {
	h.t.Helper()
	var answer wire.ChatTaskSubmitted
	h.ok("chat.task.submit", key(id), "ChatTaskSubmitted", &answer)
	return answer
}

func TestAnUnknownShapeOrAnIdentityInTheWrongPlaceIsRefused(t *testing.T) {
	h := started(t, private(t))
	if len(h.methods) != 6 {
		t.Fatal(len(h.methods))
	}
	for method := range h.methods {
		h.failed(method, `{"unknown":true}`, "refused", "invalid_ingress_request")
	}
	outcome, err := h.methods["chat.task.recover"].Handle(ctx, envelope.Request{Body: []byte(`{}`)})
	if err != nil || outcome.Code != "invalid_ingress_request" {
		t.Fatal(outcome, err)
	}
}

// A caller that left is told that nothing was done, and nothing is: the really
// prepared task is still there for the live call.
func TestACallerThatLeftChangesNothing(t *testing.T) {
	h := started(t, private(t))
	staged := h.prepared(one).Files[0].StagedPath
	gone, leave := context.WithCancel(ctx)
	leave()
	abandoned := func(method, body string) {
		t.Helper()
		id := "operation"
		if method == "chat.task.current" {
			id = ""
		}
		out, err := h.methods[method].Handle(gone, envelope.Request{OperationID: id, Body: []byte(body)})
		if err != nil || out.Status != "refused" || out.Code != "CHATGPT_TASK_JOURNAL_FAILED" || out.Data != nil {
			t.Fatal(method, out, err)
		}
		if _, err := os.Lstat(staged); err != nil {
			t.Fatal(method, err)
		}
	}
	abandoned("chat.task.recover", `{}`)
	abandoned("chat.task.current", `{"kind":"attachment","operationId":"`+one+`","facts":`+wired+`}`)
	abandoned("chat.task.prepare", preparation(other, picked(t, "x")))
	abandoned("chat.task.cancel", `{"operationId":"`+one+`","keepRecord":false}`)
	abandoned("chat.task.submit", key(one))
	if held := h.record(); held.ID != one || held.Phase != "prepared" {
		t.Fatal(held)
	}
	if got := h.submitted(one); !got.Granted {
		t.Fatal("the Send was spent by a caller that left", got)
	}
	abandoned("chat.task.finish", finished(one, ""))
	if got := h.finished(finished(one, "")); !got.Removed || got.Record == nil {
		t.Fatal(got)
	}
}

func savedObservation(context.Context, peer.Observation) error { return nil }
