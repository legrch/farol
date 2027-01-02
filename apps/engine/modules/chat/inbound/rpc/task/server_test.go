package task

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	ledgercap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/ledger"
	preparedcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/prepared"
	previewcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/preview"
	retainedcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/retained"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	conversationrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/conversation"
	operationrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/operation"
	clockclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	conversationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/conversation"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	stagingrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/staging"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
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

func (silent) Observe(context.Context) (*peerport.ObserveResult, error) {
	return &peerport.ObserveResult{
		Unknown: false,
		Changed: make(chan struct{}),
	}, nil
}

func (silent) Println(...any) {}

// later is a clock that a test moves.
type later struct {
	clockclient.Client
	by time.Duration
}

func (l *later) Now() time.Time { return l.Client.Now().Add(l.by) }

// served are the methods over prepared, opened as boot does.
func served(t *testing.T, ready tasks) map[string]envelope.Method {
	t.Helper()
	mapping := Mapping{
		Record: operationrpc.Message,
		Saved:  conversationrpc.Message,
	}
	server := connect.NewServer()
	New(ready, mapping).Register(server)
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
	t      *testing.T
	state  string
	clock  *later
	ledger interface {
		Read(context.Context, operationsvc.ReadQuery) (*operationsvc.ReadResult, error)
	}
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
	held, err := leaseclient.NewAdmission(state, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	journal, err := ledgercap.New(ledgercap.Deps{
		Observations: observations(savedObservation),
		Gate:         &sync.Mutex{},
		Records:      records,
		Lease:        held,
		Clock:        clockclient.Client{},
		Log:          silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := operationsvc.New(operationsvc.Deps{Ledger: journal})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Recover(ctx, operationsvc.RecoverCommand{Fresh: fresh}); err != nil {
		t.Fatal(err)
	}
	copies, err := stagingrepo.New(state)
	if err != nil {
		t.Fatal(err)
	}
	saves, err := conversationrepo.New(state)
	if err != nil {
		t.Fatal(err)
	}
	conversations, err := retainedcap.New(retainedcap.Deps{
		Previews: previewcap.New(&sync.Mutex{}),
		Settings: silent{},
		Gate:     &sync.Mutex{},
		Records:  saves,
		Shared:   journal,
		Clock:    clockclient.Client{},
		Log:      silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conversations.Recover(ctx, ""); err != nil {
		t.Fatal(err)
	}
	moved := &later{}
	owned, err := preparedcap.New(preparedcap.Deps{
		Gate:   &sync.Mutex{},
		Ledger: journal,
		Saved:  conversations,
		Files:  copies,
		Clock:  moved,
		Log:    silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	ready, err := tasksvc.New(tasksvc.Deps{Prepared: owned})
	if err != nil {
		t.Fatal(err)
	}
	return host{
		t:       t,
		state:   state,
		clock:   moved,
		ledger:  owner,
		methods: served(t, ready),
	}
}

// send carries the operation identity an effect needs and a read must not have.
func (h host) send(method, body string) *envelope.Outcome {
	h.t.Helper()
	id := "operation"
	if method == "chat.task.current" {
		id = ""
	}
	outcome, err := h.methods[method].Handle(ctx, envelope.Request{
		Body:        []byte(body),
		OperationID: id,
	})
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
	read, err := h.ledger.Read(ctx, operationsvc.ReadQuery{})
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
		out, err := h.methods[method].Handle(gone, envelope.Request{
			OperationID: id,
			Body:        []byte(body),
		})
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

func savedObservation(context.Context, peerport.Observation) error { return nil }

// observations is Computer's writer of page evidence, which answers as a test
// says.
type observations func(context.Context, peerport.Observation) error

func (o observations) Save(ctx context.Context, seen peerport.Observation) error {
	return o(ctx, seen)
}
