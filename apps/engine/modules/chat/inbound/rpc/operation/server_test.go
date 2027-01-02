package operation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	ledgercap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/ledger"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	clockclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
	key   = `{"operationId":"` + one + `"}`
)

type silent struct{}

func (silent) Println(...any) {}

// host drives the methods as the server does, over the real repository and
// lease of a temporary state directory. A second host over one directory is a
// restart.
type host struct {
	t       *testing.T
	ledger  *ledgercap.Capability
	methods map[string]envelope.Method
}

// served are the methods over service, opened as boot does. chain runs around
// each call.
func served(t *testing.T, service operations, chain ...connect.ServerInterceptor) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer(chain...)
	New(service).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.OperationServiceReadProcedure,
		chatv1connect.OperationServiceAcknowledgeProcedure, chatv1connect.OperationServiceRecoverProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func serve(t *testing.T, directory string) host {
	t.Helper()
	repository, err := operationrepo.New(directory)
	if err != nil {
		t.Fatal(err)
	}
	held, err := leaseclient.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	journal, err := ledgercap.New(ledgercap.Deps{
		Observations: observations(savedObservation),
		Gate:         &sync.Mutex{},
		Records:      repository,
		Lease:        held,
		Clock:        clockclient.Client{},
		Log:          silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := operationsvc.New(operationsvc.Deps{Ledger: journal})
	if err != nil {
		t.Fatal(err)
	}
	return host{t, journal, served(t, service)}
}

// preview, sent and retained write a journal as the owners of the operations do:
// in process.
func (h host) preview(id string) {
	h.t.Helper()
	if _, err := h.ledger.Prepare(context.Background(), capabilityport.PrepareLedgerParams{
		ID:   id,
		Kind: operation.Readonly,
	}); err != nil {
		h.t.Fatal(err)
	}
}

func (h host) sent(id string) {
	h.t.Helper()
	if intentResult, err := h.ledger.Intent(context.Background(), id); err != nil || !intentResult.Granted {
		h.t.Fatal(intentResult, err)
	}
}

func (h host) retained() {
	h.t.Helper()
	if _, err := h.ledger.Retain(context.Background(), capabilityport.RetainLedgerParams{
		ID:             one,
		Result:         operation.Result{State: operation.Completed},
		BeforeDispatch: false,
	}); err != nil {
		h.t.Fatal(err)
	}
}

func private(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	return directory
}

// started is a host that recovered the journal, as the desktop does.
func started(t *testing.T, directory string) host {
	t.Helper()
	h := serve(t, directory)
	h.ok("chat.operation.recover", `{"fresh":false}`, "ChatOperationRecovered", &wire.ChatOperationRecovered{})
	return h
}

// send carries the operation identity an effect needs and a read must not have.
func (h host) send(method, body string) *envelope.Outcome {
	h.t.Helper()
	identity := "operation"
	if method == "chat.operation.read" {
		identity = ""
	}
	out, err := h.methods[method].Handle(context.Background(), envelope.Request{
		OperationID: identity,
		Body:        json.RawMessage(body),
	})
	if err != nil {
		h.t.Fatal(method, err)
	}
	return out
}

// ok requires an answer that matches its closed shape, and decodes it.
func (h host) ok(method, body, shape string, into any) {
	h.t.Helper()
	out := h.send(method, body)
	if out.Status != "ok" {
		h.t.Fatal(method, out.Status, out.Code)
	}
	if err := wire.Validate(shape, out.Data); err != nil {
		h.t.Fatal(method, "answer", err, string(out.Data))
	}
	if err := json.Unmarshal(out.Data, into); err != nil {
		h.t.Fatal(err)
	}
}

func (h host) refused(method, body, code string) {
	h.t.Helper()
	if out := h.send(method, body); out.Status != "refused" || out.Code != code || out.Data != nil {
		h.t.Fatal(method, out.Status, out.Code)
	}
}

func (h host) record(method, body string) (answer wire.ChatOperationRecord) {
	h.t.Helper()
	h.ok(method, body, "ChatOperationRecord", &answer)
	return answer
}

func TestEveryMethodIsKnownAndRefusesAMalformedRequest(t *testing.T) {
	h := serve(t, private(t))
	if len(h.methods) != 3 {
		t.Fatal(len(h.methods))
	}
	for name, method := range h.methods {
		if !wire.KnownMethod(name) || method.Concurrent {
			t.Fatal(name)
		}
		h.refused(name, `{"other":1}`, "invalid_ingress_request")
		identity := ""
		if !wire.RequiresOperationID(name) {
			identity = "operation"
		}
		out, err := method.Handle(context.Background(), envelope.Request{
			OperationID: identity,
			Body:        json.RawMessage(key),
		})
		if err != nil || out.Code != "invalid_ingress_request" {
			t.Fatal(name, out, err)
		}
	}
}

// journals keeps the ledger in memory and fails where a call says so.
type journals struct {
	held    operation.Record
	found   bool
	load    error
	save    error
	persist error
	writes  int
	busy    bool // the lease is taken
}

func (j *journals) FindOperation(context.Context) (*operation.Record, error) {
	if !(j.found) {
		return nil, j.load
	}
	value := j.held
	return &value, j.load
}

func (j *journals) SaveOperation(_ context.Context, p repoport.SaveOperationParams) error {
	j.writes++
	if j.save != nil {
		return j.save
	}
	j.held, j.found = p.Next, true
	return nil
}

func (j *journals) PersistOperation(context.Context) error { return j.persist }

func (j *journals) Acquire(context.Context) (*clientport.AcquireResult, error) {
	if j.busy {
		return &clientport.AcquireResult{
			Hold: nil,
			Busy: true,
		}, nil
	}
	return &clientport.AcquireResult{
		Hold: j,
		Busy: false,
	}, nil
}
func (*journals) Verify() error  { return nil }
func (*journals) Release() error { return nil }

// noon is a clock that stands still.
type noon struct{}

func (noon) Now() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 7_000_000, time.UTC) }
func (noon) After(clientport.AfterParams) clientport.Alarm {
	panic("the ledger arms no alarm")
}

// recorded is an answer as the desktop gets it, with the writes it took.
type recorded struct {
	Status string `json:"status"`
	Code   string `json:"code"`
	Data   string `json:"data"`
	Writes int    `json:"writes"`
}

// ask is one call over a ledger that was recovered, if raw does not say that it
// was not.
type ask struct {
	method   string
	body     string
	ledger   journals
	raw      bool
	left     bool // not recovered; the caller left before
	identity *string
	before   string // a recovery asked first, whose answer is not recorded
}

func (a ask) run(t *testing.T) recorded {
	t.Helper()
	held := a.ledger
	service, err := over(ledgercap.Deps{
		Observations: observations(savedObservation),
		Gate:         &sync.Mutex{},
		Records:      &held,
		Lease:        &held,
		Clock:        noon{},
		Log:          silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a.raw {
		// An empty ledger is recovered, and the held one put in its place.
		given := held
		held = journals{}
		if _, err := service.RecoverOperations(context.Background(), operationsvc.RecoverOperationsCommand{}); err != nil {
			t.Fatal(err)
		}
		held = given
	}
	identity := "operation"
	if a.method == "read" {
		identity = ""
	}
	if a.before != "" {
		if _, err := served(t, service)["chat.operation.recover"].Handle(context.Background(), envelope.Request{
			OperationID: "before",
			Body:        json.RawMessage(a.before),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if a.identity != nil {
		identity = *a.identity
	}
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	if a.left {
		leave()
	}
	out, err := served(t, service)["chat.operation."+a.method].Handle(ctx, envelope.Request{
		RequestID:   "request",
		OperationID: identity,
		Body:        json.RawMessage(a.body),
	})
	if err != nil {
		return recorded{
			Status: "unknown",
			Writes: held.writes,
		}
	}
	return recorded{
		Status: out.Status,
		Code:   out.Code,
		Data:   string(out.Data),
		Writes: held.writes,
	}
}

// at is a ledger whose journal holds the record.
func at(record operation.Record) journals {
	return journals{
		held:  record,
		found: true,
	}
}

func kept(id string, phase operation.Phase, result *operation.Result) operation.Record {
	created := time.Date(2026, 12, 24, 11, 0, 0, 120_000_000, time.UTC)
	out := operation.Record{
		ID:      id,
		Kind:    operation.Readonly,
		Phase:   phase,
		Created: created,
		Updated: created.Add(time.Second),
	}
	if result != nil {
		out.Result, out.HasResult = *result, true
	}
	return out
}

// The answers in testdata are those of the handlers before the typed contract.
func TestTheAnswersAreTheRecordedOnes(t *testing.T) {
	full := &operation.Result{
		State:       operation.Completed,
		Code:        "DONE_1",
		Deltas:      3,
		Characters:  operation.MaxInteger,
		Attachments: 4,
		Bytes:       20 << 20,
		Cleanup:     operation.PendingCleanup,
	}
	plain := &operation.Result{State: operation.Completed}
	attached := kept(one, operation.Retained, full)
	attached.Kind = operation.Attachment
	alone := func(phase operation.Phase, result *operation.Result) journals {
		return at(kept(one, phase, result))
	}
	failing := func(held journals, change func(*journals)) journals { change(&held); return held }
	retained := func(change func(*journals)) journals { return failing(alone(operation.Retained, plain), change) }
	intended := func(change func(*journals)) journals { return failing(alone(operation.Intended, nil), change) }
	none, named := "", "operation"
	later, fresh := `{"fresh":false}`, `{"fresh":true}`
	unsaved, unknown := func(j *journals) { j.save = repoport.ErrOperationUnsaved }, func(j *journals) { j.save = repoport.ErrOperationUnknown }
	cases := map[string]ask{
		"read nothing":      {method: "read", body: `{}`},
		"read prepared":     {method: "read", body: `{}`, ledger: alone(operation.Prepared, nil)},
		"read intended":     {method: "read", body: `{}`, ledger: alone(operation.Intended, nil)},
		"read retained":     {method: "read", body: `{}`, ledger: at(attached)},
		"read acknowledged": {method: "read", body: `{}`, ledger: alone(operation.Acknowledged, plain)},
		"read unsafe": {
			method: "read",
			body:   `{}`,
			ledger: failing(alone(operation.Prepared, nil), func(j *journals) { j.load = repoport.ErrOperationUnsafe }),
		},
		"read corrupt": {
			method: "read",
			body:   `{}`,
			ledger: failing(alone(operation.Prepared, nil), func(j *journals) { j.load = repoport.ErrOperationCorrupt }),
		},
		"read unreadable": {
			method: "read",
			body:   `{}`,
			ledger: failing(alone(operation.Prepared, nil), func(j *journals) { j.load = errors.New("private detail") }),
		},
		"read caller left":  {method: "read", body: `{}`, ledger: alone(operation.Prepared, nil), left: true},
		"read operation ID": {method: "read", body: `{}`, identity: &named},
		"acknowledge":       {method: "acknowledge", body: key, ledger: at(attached)},
		"acknowledge again": {method: "acknowledge", body: key, ledger: alone(operation.Acknowledged, plain)},
		"acknowledge again lost": {
			method: "acknowledge",
			body:   key,
			ledger: failing(alone(operation.Acknowledged, plain), func(j *journals) { j.persist = errors.New("private detail") }),
		},
		"acknowledge prepared": {method: "acknowledge", body: key, ledger: alone(operation.Prepared, nil)},
		"acknowledge nothing":  {method: "acknowledge", body: key},
		"acknowledge another": {
			method: "acknowledge",
			body:   `{"operationId":"` + other + `"}`,
			ledger: alone(operation.Retained, plain),
		},
		"acknowledge no ID": {
			method: "acknowledge",
			body:   `{"operationId":"` + strings.Repeat("x", 36) + `"}`,
			ledger: alone(operation.Retained, plain),
		},
		"acknowledge unsaved":     {method: "acknowledge", body: key, ledger: retained(unsaved)},
		"acknowledge unknown":     {method: "acknowledge", body: key, ledger: retained(unknown)},
		"acknowledge unrecovered": {method: "acknowledge", body: key, ledger: alone(operation.Retained, plain), raw: true},
		"acknowledge caller left": {method: "acknowledge", body: key, ledger: alone(operation.Retained, plain), left: true},
		"acknowledge unnamed": {
			method:   "acknowledge",
			body:     key,
			ledger:   alone(operation.Retained, plain),
			identity: &none,
		},
		"acknowledge empty body": {method: "acknowledge", body: `{}`, ledger: alone(operation.Retained, plain)},
		"recover nothing":        {method: "recover", body: later, raw: true},
		"recover prepared":       {method: "recover", body: later, ledger: alone(operation.Prepared, nil), raw: true},
		"recover intended":       {method: "recover", body: later, ledger: alone(operation.Intended, nil), raw: true},
		"recover retained":       {method: "recover", body: later, ledger: alone(operation.Retained, full), raw: true},
		"recover acknowledged":   {method: "recover", body: later, ledger: alone(operation.Acknowledged, plain), raw: true},
		"recover twice": {
			method: "recover",
			body:   later,
			ledger: alone(operation.Retained, plain),
			raw:    true,
			before: later,
		},
		"recover unsaved": {method: "recover", body: later, ledger: intended(unsaved), raw: true},
		"recover unknown": {method: "recover", body: later, ledger: intended(unknown), raw: true},
		"recover caller left": {
			method: "recover",
			body:   later,
			ledger: alone(operation.Intended, nil),
			raw:    true,
			left:   true,
		},
		"recover unnamed": {
			method:   "recover",
			body:     later,
			ledger:   alone(operation.Intended, nil),
			raw:      true,
			identity: &none,
		},
		"recover half a body":    {method: "recover", body: `{}`, ledger: alone(operation.Intended, nil), raw: true},
		"recover fresh":          {method: "recover", body: fresh, ledger: alone(operation.Prepared, nil), raw: true},
		"recover fresh intended": {method: "recover", body: fresh, ledger: alone(operation.Intended, nil), raw: true},
	}
	raw, err := os.ReadFile("testdata/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]recorded
	if err := json.Unmarshal(raw, &golden); err != nil || len(golden) != len(cases) {
		t.Errorf("%d cases and %d records: %v", len(cases), len(golden), err)
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			got := test.run(t)
			if want, ok := golden[name]; !ok || got != want {
				encoded, _ := json.Marshal(map[string]recorded{name: got})
				t.Errorf("record %v, want %+v\nGOT %s", ok, want, encoded)
			}
		})
	}
}

// around leaves the call before the ledger is asked, or loses its answer after.
func around(leave func(), before bool) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if before {
				leave()
				return next(ctx, spec, stream)
			}
			if err := next(ctx, spec, stream); err != nil {
				return err
			}
			leave()
			return ctx.Err()
		}
	}
}

// An effect whose answer is lost is unknown and is not asked again: the ledger
// has one write of it. One that ended before the ledger was asked is refused.
func TestAnEffectWhoseAnswerIsLostIsUnknownAndDoneOnce(t *testing.T) {
	for name, test := range map[string]struct {
		method    string
		body      string
		phase     operation.Phase
		recovered bool
		want      operation.Phase
	}{
		"acknowledge": {"acknowledge", key, operation.Retained, true, operation.Acknowledged},
		"recover":     {"recover", `{"fresh":false}`, operation.Intended, false, operation.Retained},
	} {
		for _, before := range []bool{false, true} {
			held := journals{}
			service, err := over(ledgercap.Deps{
				Observations: observations(savedObservation),
				Gate:         &sync.Mutex{},
				Records:      &held,
				Lease:        &held,
				Clock:        noon{},
				Log:          silent{},
			})
			if err != nil {
				t.Fatal(err)
			}
			if test.recovered {
				if _, err := service.RecoverOperations(context.Background(), operationsvc.RecoverOperationsCommand{}); err != nil {
					t.Fatal(err)
				}
			}
			var result *operation.Result
			if test.phase == operation.Retained {
				result = &operation.Result{State: operation.Completed}
			}
			held.held, held.found = kept(one, test.phase, result), true
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			out, err := served(t, service, around(leave, before))["chat.operation."+test.method].Handle(ctx, envelope.Request{
				OperationID: "operation",
				Body:        json.RawMessage(test.body),
			})
			if before {
				if err != nil || out.Status != "refused" || out.Code != "CHATGPT_TASK_JOURNAL_FAILED" || held.writes != 0 || held.held.Phase != test.phase {
					t.Error(name, "before", out, err, held.writes)
				}
				continue
			}
			// The server reports an error that is returned as unknown.
			if out != nil || !errors.Is(err, context.Canceled) || held.writes != 1 || held.held.Phase != test.want {
				t.Error(name, out, err, held.writes, held.held.Phase)
			}
		}
	}
}

func savedObservation(context.Context, peerport.Observation) error { return nil }

// over is the service as boot builds it, over the ledger of these ports.
func over(parts ledgercap.Deps) (operations, error) {
	journal, err := ledgercap.New(parts)
	if err != nil {
		return nil, err
	}
	return operationsvc.New(operationsvc.Deps{Ledger: journal})
}

// observations is Computer's writer of page evidence, which answers as a test
// says.
type observations func(context.Context, peerport.Observation) error

func (o observations) Save(ctx context.Context, seen peerport.Observation) error {
	return o(ctx, seen)
}
