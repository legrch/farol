package route

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/peer"
	owner "github.com/legrch/farol/modules/chat/app/services/route"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/modules/chat/infra/clock"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/id"
	"github.com/legrch/farol/modules/chat/infra/repos/admission"
	"github.com/legrch/farol/transport/desktop"
)

var ctx = context.Background()

// registry is a task registry that proves every write and records it.
type registry struct {
	mu   sync.Mutex
	seen []string
}

func (r *registry) note(call string) peer.TaskAnswer {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, call)
	return peer.TaskAnswer{Outcome: peer.TaskDone}
}

func (r *registry) wrote() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.seen, ",")
}

func (r *registry) Begin(_ context.Context, thread string, _ uint64) peer.TaskBegun {
	return peer.TaskBegun{Answer: r.note("begin " + thread), Admission: "admission-" + thread}
}
func (r *registry) Launch(_ context.Context, task peer.TaskTurn) peer.TaskAnswer {
	return r.note("launch " + task.Thread)
}
func (r *registry) Settle(_ context.Context, task peer.TaskTurn, result turn.Write) peer.TaskAnswer {
	return r.note(fmt.Sprintf("settle %s %d", task.Thread, result))
}
func (r *registry) StartCancel(_ context.Context, task peer.TaskTurn) peer.TaskTicket {
	return peer.TaskTicket{Answer: r.note("cancel " + task.Thread), Ticket: "ticket"}
}
func (r *registry) FinishCancel(_ context.Context, cancel peer.TaskCancel) peer.TaskAnswer {
	return r.note(fmt.Sprintf("cancelled %s %d", cancel.Turn.Thread, cancel.Result))
}

type harness struct {
	t       *testing.T
	adapter adapter
	methods map[string]desktop.Method
	queue   *Queue
	tasks   *registry
}

// newHarness is the adapter over the real service, with real records, clock and
// entropy below a temporary directory.
func newHarness(t *testing.T) *harness {
	t.Helper()
	records, err := admission.New(filepath.Join(t.TempDir(), "provider-turns"), clock.System{})
	if err != nil {
		t.Fatal(err)
	}
	queue, tasks := NewQueue(), &registry{}
	service, err := owner.New(owner.Dependencies{Gate: gate.New(), Records: records, Tasks: tasks, Page: queue, Host: queue,
		Clock: clock.System{}, Entropy: id.Random{}, Log: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := Seal(ctx, service); err != nil {
			t.Error(err)
		}
	})
	h := &harness{t: t, queue: queue, tasks: tasks, adapter: adapter{service: service, queue: queue, cancelWait: cancelWait}}
	h.methods = methods(h.adapter)
	return h
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// invoke sends one request as the server would, its operation identity
// included for an effect.
func invoke(t *testing.T, set map[string]desktop.Method, name, body string) (*desktop.Outcome, error) {
	t.Helper()
	request := desktop.Request{RequestID: "request", Body: json.RawMessage(body)}
	if wire.RequiresOperationID(name) {
		request.OperationID = "operation"
	}
	method, registered := set[name]
	if !registered {
		t.Fatal("no method", name)
	}
	return method.Handle(ctx, request)
}

// call sends a chat.route request and renders its outcome: the data of an ok
// one, else the status, the code and any data.
func (h *harness) call(method, body string) string {
	h.t.Helper()
	outcome, err := invoke(h.t, h.methods, "chat.route."+method, body)
	if err != nil {
		h.t.Fatal(method, err)
	}
	if outcome.Status == "ok" {
		return string(outcome.Data)
	}
	return strings.TrimSpace(outcome.Status + " " + outcome.Code + " " + string(outcome.Data))
}

func (h *harness) expect(method, body, want string) {
	h.t.Helper()
	if got := h.call(method, body); got != want {
		h.t.Fatalf("%s %s: got %s, want %s", method, body, got, want)
	}
}

// decode is call for an ok answer of the given shape.
func decode[T any](h *harness, method, body string) T {
	h.t.Helper()
	got := h.call(method, body)
	var value T
	if err := json.Unmarshal([]byte(got), &value); err != nil {
		h.t.Fatal(method, got)
	}
	return value
}

func receive(thread, name string) string {
	return fmt.Sprintf(`{"thread":%q,"key":%q,"binding":%q,"mentions":[]}`, thread, digest(thread+name), digest("binding"))
}

func only(id string) string { return fmt.Sprintf(`{"turn":%q}`, id) }

// admitted receives and admits a turn and returns its IDs.
func (h *harness) admitted(thread, name string) wire.ChatRouteReceived {
	h.t.Helper()
	got := decode[wire.ChatRouteReceived](h, "receive", receive(thread, name))
	h.expect("admit", fmt.Sprintf(`{"turn":%q,"intent":%q}`, got.Turn, digest("intent")), `{}`)
	return got
}

// started runs a turn up to its page and returns its IDs and epoch.
func (h *harness) started(thread, name string) (wire.ChatRouteReceived, string) {
	h.t.Helper()
	got := h.admitted(thread, name)
	begun := decode[wire.ChatRouteBegun](h, "begin", only(got.Turn))
	h.expect("start", only(got.Turn), fmt.Sprintf(`{"epoch":%q}`, begun.Epoch))
	return got, begun.Epoch
}

// sent is started with a granted and reported Send.
func (h *harness) sent(thread, name string) (wire.ChatRouteReceived, string) {
	h.t.Helper()
	got, epoch := h.started(thread, name)
	grant := decode[wire.ChatRouteGranted](h, "grant", fmt.Sprintf(`{"turn":%q,"epoch":%q}`, got.Turn, epoch))
	h.expect("report", fmt.Sprintf(`{"turn":%q,"epoch":%q,"grant":%q,"activation":"pressed"}`, got.Turn, epoch, grant.Grant), `{"accepted":true}`)
	return got, epoch
}

// ran waits for the registry to hold the writes.
func (h *harness) ran(want string) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for h.tasks.wrote() != want {
		if time.Now().After(deadline) {
			h.t.Fatal("tasks", h.tasks.wrote())
		}
		time.Sleep(time.Millisecond)
	}
}

// The schema's chat.route methods are the served ones, and those that write to
// the disk or wait for the desktop leave the pipe reader.
func TestEveryMethodOfTheSchemaIsServed(t *testing.T) {
	var served, declared, beside []string
	for name, method := range Methods(nil, nil) {
		served = append(served, name)
		if method.Concurrent {
			beside = append(beside, strings.TrimPrefix(name, "chat.route."))
		}
	}
	for _, name := range wire.MethodNames() {
		if strings.HasPrefix(name, "chat.route.") {
			declared = append(declared, name)
		}
	}
	slices.Sort(served)
	slices.Sort(beside)
	if !slices.Equal(served, declared) || len(served) != 22 {
		t.Fatal(served, declared)
	}
	if want := []string{"admit", "begin", "cancel", "lost", "next", "refuse", "settle", "start"}; !slices.Equal(beside, want) {
		t.Fatal(beside)
	}
}

func TestWithoutAStateDirectoryEveryMethodIsUnavailable(t *testing.T) {
	set := Methods(nil, NewQueue())
	for name, body := range bodies {
		outcome, err := invoke(t, set, name, body)
		if err != nil || outcome.Status != "unavailable" || outcome.Code != "route_turn_unavailable" {
			t.Fatal(name, outcome, err)
		}
	}
}

// A body that is not exactly the method's shape never reaches the service.
func TestAMalformedRequestIsRefusedBeforeTheService(t *testing.T) {
	set := Methods(nil, nil)
	for name, body := range bodies {
		var fields map[string]any
		if err := json.Unmarshal([]byte(body), &fields); err != nil {
			t.Fatal(name, err)
		}
		broken := map[string]string{"an unknown field": `{"prompt":"x"` + strings.TrimPrefix(strings.Replace(body, "{", "{,", 1), "{")}
		if len(fields) == 0 {
			broken["an unknown field"] = `{"prompt":"x"}`
		}
		for field := range fields {
			wrong := map[string]any{}
			for key, value := range fields {
				wrong[key] = value
			}
			wrong[field] = []any{map[string]any{"text": "x"}}
			raw, _ := json.Marshal(wrong)
			broken["a wrong "+field] = string(raw)
		}
		broken["no object"] = `[]`
		for what, raw := range broken {
			outcome, err := invoke(t, set, name, raw)
			if err != nil || outcome.Code != "invalid_ingress_request" {
				t.Fatal(name, what, raw, outcome, err)
			}
		}
		// An effect carries its operation identity and a read none.
		request := desktop.Request{Body: json.RawMessage(body)}
		if !wire.RequiresOperationID(name) {
			request.OperationID = "operation"
		}
		if outcome, err := set[name].Handle(ctx, request); err != nil || outcome.Code != "invalid_ingress_request" {
			t.Fatal(name, outcome, err)
		}
	}
}

// One well-formed body of every method.
var bodies = func() map[string]string {
	sum := strings.Repeat("a", 64)
	call := "farol_call_" + strings.Repeat("a", 32)
	set := map[string]string{
		"receive":    `{"thread":"t","key":"` + sum + `","binding":"` + sum + `","mentions":[{"id":"` + call + `","call":true}]}`,
		"admit":      `{"turn":"1","intent":"` + sum + `"}`,
		"abandon":    `{"turn":"1"}`,
		"begin":      `{"turn":"1"}`,
		"start":      `{"turn":"1"}`,
		"refuse":     `{"turn":"1","code":"ROUTE_B_REFUSED"}`,
		"call":       `{"turn":"1","request":"r","digest":"` + sum + `"}`,
		"output":     `{"turn":"1","key":"` + sum + `","binding":"` + sum + `","unreadable":false,"calls":[],"outputs":[]}`,
		"finish":     `{"turn":"1","round":"2"}`,
		"deliver":    `{"turn":"1","answer":true}`,
		"break":      `{"turn":"1"}`,
		"grant":      `{"turn":"1","epoch":"1"}`,
		"report":     `{"turn":"1","epoch":"1","grant":"3","activation":"pressed"}`,
		"settle":     `{"turn":"1","page":"completed","matches":true}`,
		"lost":       `{"turn":"1","round":"2"}`,
		"cancel":     `{"thread":"t","epoch":"1"}`,
		"summarize":  `{"thread":"t"}`,
		"summarized": `{"thread":"t","summary":"1"}`,
		"inspect":    `{"thread":"t"}`,
		"drain":      `{}`,
		"next":       `{}`,
		"stopped":    `{"request":"1","evidence":"cancelled"}`,
	}
	named := map[string]string{}
	for name, body := range set {
		named["chat.route."+name] = body
	}
	return named
}()

// A turn code is a refusal under that code; anything else stays unknown.
func TestOnlyATurnCodeIsARefusal(t *testing.T) {
	outcome, err := refusal(fmt.Errorf("wrapped: %w", turn.ProviderBusy))
	if err != nil || outcome.Status != "refused" || outcome.Code != "FAROL_PROVIDER_BUSY" {
		t.Fatal(outcome, err)
	}
	unnamed := errors.New("unnamed")
	if outcome, err := refusal(unnamed); outcome != nil || err != unnamed {
		t.Fatal(outcome, err)
	}
	if outcome, err := done(unnamed); outcome != nil || err != unnamed {
		t.Fatal(outcome, err)
	}
	for value, want := range map[turn.Host]string{turn.HostNothing: "ended", turn.HostCompleted: "completed",
		turn.HostFailed: "failed", turn.HostWaiting: "waiting"} {
		if got := host(value); got != want {
			t.Fatal(value, got)
		}
	}
}
