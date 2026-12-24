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

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/id"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/admission"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

var ctx = context.Background()

// registry is a task registry that proves every write and records it.
type registry struct {
	mu   sync.Mutex
	seen []string
	// outcomes forces the answer of a call by its name.
	outcomes map[string]peer.TaskOutcome
}

func (r *registry) note(call string) peer.TaskAnswer {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, call)
	if outcome, forced := r.outcomes[strings.Fields(call)[0]]; forced {
		return peer.TaskAnswer{Outcome: outcome}
	}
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

// store is the real records, except where a test forces an answer or holds one
// back.
type store struct {
	repo.TurnAdmissionStore
	mu      sync.Mutex
	admit   repo.TurnAdmission
	release repo.TurnRelease
	held    chan struct{}
}

func (s *store) Admit(ctx context.Context, key, intent string) repo.TurnAdmission {
	s.mu.Lock()
	forced, held := s.admit, s.held
	s.mu.Unlock()
	if held != nil {
		<-held
	}
	got := s.TurnAdmissionStore.Admit(ctx, key, intent)
	if forced != "" {
		return forced
	}
	return got
}

func (s *store) Release(ctx context.Context, key string) repo.TurnRelease {
	s.mu.Lock()
	forced := s.release
	s.mu.Unlock()
	if forced != "" {
		return forced
	}
	return s.TurnAdmissionStore.Release(ctx, key)
}

// idle stands for the task calls: none runs unless a test holds one.
type idle struct{ held chan struct{} }

func (i *idle) Wait(ctx context.Context) error {
	if i.held == nil {
		return nil
	}
	select {
	case <-i.held:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type harness struct {
	t       *testing.T
	turns   *Turns
	methods map[string]desktop.Method
	queue   *Queue
	tasks   *registry
	records *store
	calls   *idle
}

// newHarness is the adapter over the real service, with real records, clock and
// entropy below a temporary directory.
func newHarness(t *testing.T) *harness {
	t.Helper()
	records, err := admission.New(filepath.Join(t.TempDir(), "provider-turns"), clock.System{})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, queue: NewQueue(), tasks: &registry{}, records: &store{TurnAdmissionStore: records}, calls: &idle{}}
	service, err := owner.New(owner.Dependencies{Gate: gate.New(), Records: h.records, Tasks: h.tasks, Page: h.queue,
		Host: h.queue, Clock: clock.System{}, Entropy: id.Random{}, Log: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	h.turns = New(service, h.queue, h.calls)
	h.methods = h.turns.Methods()
	t.Cleanup(func() {
		if err := h.turns.Seal(ctx); err != nil {
			t.Error(err)
		}
	})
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
	for name, method := range (*Turns)(nil).Methods() {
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
	set := New(nil, NewQueue(), nil).Methods()
	for name, body := range bodies {
		outcome, err := invoke(t, set, name, body)
		if err != nil || outcome.Status != "unavailable" || outcome.Code != "route_turn_unavailable" {
			t.Fatal(name, outcome, err)
		}
	}
}

// A body that is not exactly the method's shape never reaches the service.
func TestAMalformedRequestIsRefusedBeforeTheService(t *testing.T) {
	set := New(nil, nil, nil).Methods()
	for name, body := range bodies {
		var fields map[string]any
		if err := json.Unmarshal([]byte(body), &fields); err != nil {
			t.Fatal(name, err)
		}
		broken := map[string]string{"an unknown field": `{"prompt":"x",` + body[1:]}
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

// A refusal of something that may have been stored is unknown under its code;
// a proven one is refused.
func TestAnUnprovenRefusalIsUnknownUnderItsCode(t *testing.T) {
	admit := func(id string) string { return fmt.Sprintf(`{"turn":%q,"intent":%q}`, id, digest("intent")) }
	for _, row := range []struct {
		name string
		step func(h *harness, id string) string
		want string
	}{
		{"a record not proven durable", func(h *harness, id string) string {
			h.records.admit = repo.TurnUnknown
			return h.call("admit", admit(id))
		}, "unknown FAROL_TURN_STATE_UNKNOWN"},
		{"a record not created", func(h *harness, id string) string {
			h.records.admit = repo.TurnUnavailable
			return h.call("admit", admit(id))
		}, "refused FAROL_TURN_JOURNAL_UNAVAILABLE"},
		{"a recorded turn", func(h *harness, id string) string {
			h.records.admit = repo.TurnReplayed
			return h.call("admit", admit(id))
		}, "refused FAROL_TURN_ALREADY_SUBMITTED"},
		{"an unproven begin", func(h *harness, id string) string {
			h.tasks.outcomes = map[string]peer.TaskOutcome{"begin": peer.TaskUnreadable}
			h.call("admit", admit(id))
			return h.call("begin", only(id))
		}, "unknown FAROL_TURN_STATE_UNKNOWN"},
		{"a refused begin", func(h *harness, id string) string {
			h.tasks.outcomes = map[string]peer.TaskOutcome{"begin": peer.TaskRefused}
			h.call("admit", admit(id))
			return h.call("begin", only(id))
		}, "refused FAROL_TURN_STATE_INVALID"},
		{"a refused begin whose record may stay", func(h *harness, id string) string {
			h.tasks.outcomes = map[string]peer.TaskOutcome{"begin": peer.TaskRefused}
			h.records.release = repo.ReleaseUnknown
			h.call("admit", admit(id))
			return h.call("begin", only(id))
		}, "unknown FAROL_TURN_STATE_INVALID"},
		{"an unproven launch", func(h *harness, id string) string {
			h.tasks.outcomes = map[string]peer.TaskOutcome{"launch": peer.TaskUnreadable}
			h.call("admit", admit(id))
			h.call("begin", only(id))
			return h.call("start", only(id))
		}, "unknown FAROL_TURN_STATE_UNKNOWN"},
	} {
		h := newHarness(t)
		got := decode[wire.ChatRouteReceived](h, "receive", receive("t", "a"))
		if answered := row.step(h, got.Turn); answered != row.want {
			t.Fatal(row.name, answered)
		}
		// The turn is refused either way.
		h.expect("inspect", `{"thread":"t"}`, `{"held":false,"epoch":"`+map[bool]string{false: "0", true: "1"}[strings.Contains(row.name, "begin") || strings.Contains(row.name, "launch")]+`","active":0}`)
	}
}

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
