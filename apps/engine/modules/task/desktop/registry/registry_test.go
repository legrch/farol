package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

var requestShapes = map[string]string{
	"task.registry.open": "Empty", "task.registry.read": "Empty", "task.registry.drain": "Empty",
	"task.registry.admit": "TaskRegistryAdmit", "task.registry.begin": "TaskRegistryTurn",
	"task.registry.launch": "TaskRegistryTurn", "task.registry.cancel": "TaskRegistryTurn",
	"task.registry.settle": "TaskRegistrySettle", "task.registry.cancelled": "TaskRegistryCancelled",
	"task.registry.observe": "TaskRegistryObserve", "task.registry.edit": "TaskRegistryEdit",
	"task.registry.close": "TaskRegistryClose", "task.registry.steps": "TaskRegistryCommand",
}

type silent struct{}

func (silent) Println(...any) {}

// host drives the methods as the server does, over the real repository and
// lease of a temporary state directory.
type host struct {
	t       *testing.T
	service *owner.Service
	methods map[string]desktop.Method
}

// stop ends the service, as the end of the run does.
func (h host) stop() {
	h.t.Helper()
	if _, err := h.service.Close(context.Background(), owner.CloseCommand{}); err != nil {
		h.t.Fatal(err)
	}
}

func serve(t *testing.T, directory string) host {
	t.Helper()
	repository, err := registryrepo.New(filepath.Join(directory, "live-tasks"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := lease.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	service := owner.New(owner.Dependencies{
		Repository: repository, Lease: held, Clock: clock.System{}, IDs: id.Random{}, Log: silent{},
		Gate: &sync.Mutex{},
	})
	h := host{t, service, Methods(service)}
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

func (h host) call(method, operation, body string) *desktop.Outcome {
	h.t.Helper()
	out, err := h.methods[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: json.RawMessage(body)})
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
func (h host) send(method, body string) *desktop.Outcome {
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

// turnOf is the turnId of a task's admission, "turn" where there is none.
func (h host) turnOf(id string) string {
	h.t.Helper()
	var state wire.TaskRegistryState
	if out := h.send("task.registry.read", `{}`); out.Status == "ok" {
		if err := json.Unmarshal(out.Data, &state); err != nil {
			h.t.Fatal(err)
		}
	}
	for _, task := range state.Tasks {
		if task.TaskId == id {
			return task.TurnId
		}
	}
	return "turn"
}

var named = regexp.MustCompile(`"taskId":"([^"]*)"`)

// of completes a request about a task with the name of its admission.
func (h host) of(body string) string {
	h.t.Helper()
	return named.ReplaceAllStringFunc(body, func(field string) string {
		return field + `,"turnId":"` + h.turnOf(named.FindStringSubmatch(field)[1]) + `"`
	})
}

// valid is one acceptable request of every method, those about a task before of
// has named its admission.
var valid = map[string]string{
	"task.registry.open": `{}`, "task.registry.read": `{}`, "task.registry.drain": `{}`,
	"task.registry.admit":     `{"origin":"thread","threadId":"t","epoch":"1"}`,
	"task.registry.begin":     `{"taskId":"t","epoch":"1"}`,
	"task.registry.launch":    `{"taskId":"t","epoch":"1"}`,
	"task.registry.cancel":    `{"taskId":"t","epoch":"1"}`,
	"task.registry.settle":    `{"taskId":"t","epoch":"1","result":"completed"}`,
	"task.registry.cancelled": `{"ticket":"ticket","epoch":"1","result":"cancelled"}`,
	"task.registry.observe":   `{"taskId":"t","window":"opened"}`,
	"task.registry.edit":      `{"taskId":"t","pinned":true}`,
	"task.registry.close":     `{"taskId":"t"}`,
	"task.registry.steps":     `{"command":"close","task":"t"}`,
}

func TestEveryMethodIsOnTheWire(t *testing.T) {
	h := serve(t, private(t))
	var wired []string
	for _, name := range wire.MethodNames() {
		if strings.HasPrefix(name, "task.registry.") {
			wired = append(wired, name)
		}
	}
	if len(wired) != len(h.methods) || len(h.methods) != len(requestShapes) {
		t.Fatal(wired)
	}
	for _, name := range wired {
		method, ok := h.methods[name]
		// One at a time, so that answers leave in the order of the revisions.
		if !ok || method.Concurrent || wire.RequiresOperationID(name) == reads(name) {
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
	h.change("task.registry.admit", valid["task.registry.admit"])
	h.change("task.registry.begin", h.of(valid["task.registry.begin"]))
	h.change("task.registry.launch", h.of(valid["task.registry.launch"]))
	var drained wire.TaskRegistryDrained
	h.ok("task.registry.drain", `{}`, "TaskRegistryDrained", &drained)
	if len(drained.Running) != 1 || drained.Running[0].TaskId != "t" || !drained.Running[0].TurnInFlight {
		t.Fatalf("%+v", drained)
	}
	for _, method := range []string{"admit", "begin", "launch", "edit", "close"} {
		h.refused("task.registry."+method, h.of(valid["task.registry."+method]), "TASK_OPERATION_IN_PROGRESS")
	}
	h.refused("task.registry.observe", h.of(`{"taskId":"t","agentStart":{"phase":"running","workspaceId":"w","parentDelivery":"not_applicable","workspaceEnforcement":"not_applicable","resultAvailable":false}}`), "TASK_OPERATION_IN_PROGRESS")
	var ticket wire.TaskRegistryTicket
	h.ok("task.registry.cancel", h.of(valid["task.registry.cancel"]), "TaskRegistryTicket", &ticket)
	h.change("task.registry.cancelled", `{"ticket":"`+ticket.Ticket+`","epoch":"1","result":"cancelled"}`)
	h.change("task.registry.settle", h.of(valid["task.registry.settle"]))
	h.change("task.registry.observe", h.of(valid["task.registry.observe"]))
	if got := h.read(); !slices.Equal([]string{got.Tasks[0].Lifecycle}, []string{"cancelled"}) {
		t.Fatalf("%+v", got)
	}
}
