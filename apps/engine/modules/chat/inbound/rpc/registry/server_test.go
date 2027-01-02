package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/pkg/invocation"
)

var requestShapes = map[string]string{
	"task.registry.open":      "TaskRegistryOpen",
	"task.registry.read":      "Empty",
	"task.registry.drain":     "Empty",
	"task.registry.admit":     "Empty",
	"task.registry.cancel":    "TaskRegistryRef",
	"task.registry.cancelled": "TaskRegistryCancelled",
	"task.registry.observe":   "TaskRegistryObserve",
	"task.registry.edit":      "TaskRegistryEdit",
	"task.registry.close":     "TaskRegistryRef",
	"task.registry.steps":     "TaskRegistryCommand",
	"task.context.recover":    "Empty",
	"task.context.delete":     "TaskContextDelete",
}

type silent struct{}

func (silent) Println(...any) {}

// host drives the methods as the server does, over the real repository and
// lease of a temporary state directory.
type host struct {
	t             *testing.T
	registryOwner interface {
		CloseRegistry(context.Context) error
	}
	methods map[string]envelope.Method
}

// methods opens the server as boot does.
func methods(t *testing.T, service tasks) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(service).Register(server)
	opened, err := rpc.Bind(server, invocation.Name,
		chatv1connect.RegistryServiceOpenProcedure, chatv1connect.RegistryServiceReadProcedure,
		chatv1connect.RegistryServiceAdmitProcedure, chatv1connect.RegistryServiceCancelProcedure,
		chatv1connect.RegistryServiceCancelledProcedure, chatv1connect.RegistryServiceObserveProcedure,
		chatv1connect.RegistryServiceEditProcedure, chatv1connect.RegistryServiceCloseProcedure,
		chatv1connect.RegistryServiceDrainProcedure, chatv1connect.RegistryServiceStepsProcedure,
		chatv1connect.RegistryServiceRecoverContextsProcedure, chatv1connect.RegistryServiceDeleteContextProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

// stop ends the service, as the end of the run does.
func (h host) stop() {
	h.t.Helper()
	if err := h.registryOwner.CloseRegistry(context.Background()); err != nil {
		h.t.Fatal(err)
	}
}

func serve(t *testing.T, directory string) host {
	t.Helper()
	return serveWith(t, directory, id.Random{}.New)
}

func serveWith(t *testing.T, directory string, newID func() (string, error)) host {
	t.Helper()
	repository, err := registryrepo.New(directory)
	if err != nil {
		t.Fatal(err)
	}
	held, err := leaseclient.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	service := registrysvc.New(registrysvc.Deps{
		Setup:      taskSetup(func(context.Context) bool { return true }),
		Repository: repository,
		Lease:      held,
		Now:        clock.System{}.Now,
		IDs:        identityclient.New(newID),
		Log:        silent{},
		Gate:       &sync.Mutex{},
		Contexts:   &contexts{err: errors.New("no context")},
	})
	h := host{t, service, methods(t, service)}
	t.Cleanup(h.stop)
	return h
}

func private(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

func opened(t *testing.T) host {
	t.Helper()
	h := serve(t, private(t))
	h.ok("task.registry.open", `{}`, "TaskRegistryState", &wire.TaskRegistryState{})
	return h
}

func (h host) call(method, operation, body string) *envelope.Outcome {
	h.t.Helper()
	out, err := h.methods[method].Handle(context.Background(), envelope.Request{
		OperationID: operation,
		Body:        json.RawMessage(body),
	})
	if err != nil {
		h.t.Fatal(method, err)
	}
	return out
}

// reads are the methods that change nothing.
func reads(method string) bool {
	return method == "task.registry.read" || method == "task.registry.steps"
}

// send carries the operation identity an effect needs and a read must not have.
func (h host) send(method, body string) *envelope.Outcome {
	h.t.Helper()
	operation := "operation"
	if reads(method) {
		operation = ""
	}
	return h.call(method, operation, body)
}

// ok requires an answer that matches its closed shape, and decodes it.
func (h host) ok(method, body, shape string, into any) {
	h.t.Helper()
	if err := wire.Validate(requestShapes[method], []byte(body)); err != nil {
		h.t.Fatal(method, "request", err)
	}
	out := h.send(method, body)
	if out.Status != "ok" {
		h.t.Fatal(method, out.Status, out.Code)
	}
	if err := wire.Validate(shape, out.Data); err != nil {
		h.t.Fatal(method, "answer", err)
	}
	if err := json.Unmarshal(out.Data, into); err != nil {
		h.t.Fatal(err)
	}
}

func (h host) change(method, body string) wire.TaskRegistryChange {
	h.t.Helper()
	var result wire.TaskRegistryChange
	h.ok(method, body, "TaskRegistryChange", &result)
	return result
}

func (h host) refused(method, body, code string) {
	h.t.Helper()
	if out := h.send(method, body); out.Status != "refused" || out.Code != code || len(out.Data) != 0 {
		h.t.Fatal(method, body, out.Status, out.Code, "want", code)
	}
}

func (h host) read() wire.TaskRegistryState {
	h.t.Helper()
	var result wire.TaskRegistryState
	h.ok("task.registry.read", `{}`, "TaskRegistryState", &result)
	return result
}

// admit adds an idle task and answers its identity.
func (h host) admit() string {
	h.t.Helper()
	return h.change("task.registry.admit", `{}`).Task.TaskId
}

// first is the task that the requests of these tests call "t": the first one
// that is held, "t" and "turn" where there is none.
func (h host) first() (known, turn string) {
	h.t.Helper()
	var state wire.TaskRegistryState
	if out := h.send("task.registry.read", `{}`); out.Status == "ok" {
		if err := json.Unmarshal(out.Data, &state); err != nil {
			h.t.Fatal(err)
		}
	}
	if len(state.Tasks) == 0 {
		return "t", "turn"
	}
	return state.Tasks[0].TaskId, state.Tasks[0].TurnId
}

// of completes a request about "t" with its identity and the name of its
// admission.
func (h host) of(body string) string {
	h.t.Helper()
	known, turn := h.first()
	return strings.Replace(body, `"taskId":"t"`, `"taskId":"`+known+`","turnId":"`+turn+`"`, 1)
}

// named is a command about "t", which names a task without its admission.
func (h host) named(body string) string {
	h.t.Helper()
	known, _ := h.first()
	return strings.Replace(body, `"task":"t"`, `"task":"`+known+`"`, 1)
}

// valid is one acceptable request of every method, those about a task before of
// has named its admission.
var valid = map[string]string{
	"task.registry.open":      `{}`,
	"task.registry.read":      `{}`,
	"task.registry.drain":     `{}`,
	"task.registry.admit":     `{}`,
	"task.registry.cancel":    `{"taskId":"t"}`,
	"task.registry.cancelled": `{"ticket":"ticket","result":"cancelled"}`,
	"task.registry.observe":   `{"taskId":"t","window":"opened"}`,
	"task.registry.edit":      `{"taskId":"t","pinned":true}`,
	"task.registry.close":     `{"taskId":"t"}`,
	"task.registry.steps":     `{"command":"close","task":"t"}`,
}

func TestEveryMethodIsOnTheWire(t *testing.T) {
	h := serve(t, private(t))
	var wired []string
	for _, name := range wire.MethodNames() {
		if strings.HasPrefix(name, "task.registry.") || strings.HasPrefix(name, "task.context.") {
			wired = append(wired, name)
		}
	}
	if len(wired) != len(h.methods) || len(h.methods) != len(requestShapes) {
		t.Fatal(wired)
	}
	for _, name := range wired {
		method, ok := h.methods[name]
		// The registry's own are served one at a time, so that answers leave in
		// the order of the revisions; a context may wait long, beside them.
		beside := strings.HasPrefix(name, "task.context.")
		if !ok || method.Concurrent != beside || wire.RequiresOperationID(name) == reads(name) {
			t.Fatal(name)
		}
	}
}

func TestAMalformedRequestReachesNothing(t *testing.T) {
	directory := private(t)
	h := serve(t, directory)
	for method, body := range valid {
		body = h.of(body)
		bodies := []string{`[]`, `{"unknown":1}`, body + `{}`}
		if body != `{}` {
			// An unknown field, then a known one of another type.
			bodies = append(bodies, strings.TrimSuffix(body, "}")+`,"unknown":1}`)
			var fields map[string]any
			if err := json.Unmarshal([]byte(body), &fields); err != nil {
				t.Fatal(err)
			}
			for name := range fields {
				wrong := map[string]any{}
				for other, value := range fields {
					wrong[other] = value
				}
				wrong[name] = 7
				raw, _ := json.Marshal(wrong)
				bodies = append(bodies, string(raw))
			}
		}
		// A request about a task that does not name its admission.
		if strings.Contains(body, `"turnId"`) {
			bodies = append(bodies, valid[method])
		}
		for _, bad := range bodies {
			h.refused(method, bad, "invalid_ingress_request")
		}
		// An effect without an operation identity, a read with one.
		operation := ""
		if reads(method) {
			operation = "operation"
		}
		if out := h.call(method, operation, body); out.Code != "invalid_ingress_request" {
			t.Fatal(method, out.Code)
		}
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestBeforeOpenEveryMethodIsRefusedAndNothingIsCreated(t *testing.T) {
	directory := private(t)
	h := serve(t, directory)
	for method, body := range valid {
		if method != "task.registry.open" {
			h.refused(method, h.of(body), "TASK_STATE_UNAVAILABLE")
		}
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestAfterDrainNewWorkIsRefusedAndResultsAreTaken(t *testing.T) {
	h := opened(t)
	h.admit()
	h.change("task.registry.observe", h.of(`{"taskId":"t","activity":"running"}`))
	h.ok("task.registry.drain", `{}`, "TaskRegistryDrained", &wire.TaskRegistryDrained{})
	for _, method := range []string{"admit", "edit", "close"} {
		h.refused("task.registry."+method, h.of(valid["task.registry."+method]), "TASK_OPERATION_IN_PROGRESS")
	}
	var ticket wire.TaskRegistryTicket
	h.ok("task.registry.cancel", h.of(valid["task.registry.cancel"]), "TaskRegistryTicket", &ticket)
	h.change("task.registry.cancelled", `{"ticket":"`+ticket.Ticket+`","result":"cancelled"}`)
	h.change("task.registry.observe", h.of(valid["task.registry.observe"]))
	if got := h.read(); !slices.Equal([]string{got.Tasks[0].Lifecycle}, []string{"cancelled"}) {
		t.Fatalf("%+v", got)
	}
}

// counted names the tasks and tickets in turn, so that an answer can be said
// whole.
type counted struct {
	next int
}

func (c *counted) New() (string, error) {
	c.next++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", c.next), nil
}

// exact requires the whole answer of a call, byte by byte.
func (h host) exact(method, body, want string) {
	h.t.Helper()
	if out := h.send(method, body); out.Status != "ok" || string(out.Data) != want {
		h.t.Fatal(method, out.Status, out.Code, string(out.Data), "want", want)
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	h := opened(t)
	h.admit()
	before := h.read()
	left, leave := context.WithCancel(t.Context())
	leave()
	for method, body := range everyMethod() {
		operation := "operation"
		if reads(method) {
			operation = ""
		}
		out, err := h.methods[method].Handle(left, envelope.Request{
			OperationID: operation,
			Body:        json.RawMessage(h.of(body)),
		})
		if out != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(method, out, err)
		}
	}
	// Neither a change nor a drain: the same tasks, and new work is still taken.
	if after := h.read(); !reflect.DeepEqual(after, before) {
		t.Fatalf("%+v", after)
	}
	h.admit()
}

// everyMethod is valid with the two of the contexts.
func everyMethod() map[string]string {
	all := maps.Clone(valid)
	all["task.context.recover"], all["task.context.delete"] = `{}`, `{"taskId":"gone"}`
	return all
}

// taskSetup is Computer's answer about the ChatGPT setup, as a test says.
type taskSetup func(context.Context) bool

func (s taskSetup) TaskReady(ctx context.Context) bool {
	return s(ctx)
}
