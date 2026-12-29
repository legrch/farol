package operation

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/lease"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
	key   = `{"operationId":"` + one + `"}`
)

var shared operation.Journal

type silent struct{}

func (silent) Println(...any) {}

// host drives the methods as the server does, over the real repository and
// lease of a temporary state directory. A second host over one directory is a
// restart.
type host struct {
	t       *testing.T
	ledger  *ledger.Service
	methods map[string]envelope.Method
}

// served are the methods over service, opened as boot does. chain runs around
// each call.
func served(t *testing.T, service *ledger.Service, chain ...connect.ServerInterceptor) map[string]envelope.Method {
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
	held, err := lease.NewAdmission(directory, "test-build")
	if err != nil {
		t.Fatal(err)
	}
	service, err := ledger.New(ledger.Dependencies{
		SaveObservation: savedObservation, Gate: &sync.Mutex{}, Records: repository, Lease: held, Clock: clock.System{}, Log: silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return host{t, service, served(t, service)}
}

// preview, sent and retained write a journal as the owners of the operations do:
// in process.
func (h host) preview(journal operation.Journal, id string) {
	h.t.Helper()
	if _, err := h.ledger.Prepare(context.Background(), ledger.PrepareCommand{Journal: journal, ID: id, Kind: operation.Readonly}); err != nil {
		h.t.Fatal(err)
	}
}

func (h host) sent(journal operation.Journal, id string) {
	h.t.Helper()
	if got, err := h.ledger.Intent(context.Background(), ledger.IntentCommand{Journal: journal, ID: id}); err != nil || !got.Granted {
		h.t.Fatal(got, err)
	}
}

func (h host) retained() {
	h.t.Helper()
	if _, err := h.ledger.Retain(context.Background(), ledger.RetainCommand{ID: one, Result: operation.Result{State: operation.Completed}}); err != nil {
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

// started is a host that recovered both kinds of journal, as the desktop does.
func started(t *testing.T, directory string) host {
	t.Helper()
	h := serve(t, directory)
	h.ok("chat.operation.recover", `{"deep":false,"fresh":false}`, "ChatOperationRecovered", &wire.ChatOperationRecovered{})
	h.ok("chat.operation.recover", `{"deep":true,"fresh":false}`, "ChatOperationRecovered", &wire.ChatOperationRecovered{})
	return h
}

// send carries the operation identity an effect needs and a read must not have.
func (h host) send(method, body string) *envelope.Outcome {
	h.t.Helper()
	identity := "operation"
	if method == "chat.operation.read" {
		identity = ""
	}
	out, err := h.methods[method].Handle(context.Background(), envelope.Request{OperationID: identity, Body: json.RawMessage(body)})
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
		out, err := method.Handle(context.Background(), envelope.Request{OperationID: identity, Body: json.RawMessage(key)})
		if err != nil || out.Code != "invalid_ingress_request" {
			t.Fatal(name, out, err)
		}
	}
}

// journals keeps the ledger in memory and fails where a call says so.
type journals struct {
	held                         map[operation.Journal]operation.Record
	load, save, persist, history error
	writes                       int
	lost                         int  // the write that fails with save, counted from one
	busy                         bool // the lease is taken
}

func (j *journals) Load(_ context.Context, journal operation.Journal) (operation.Record, bool, error) {
	held, found := j.held[journal]
	return held, found, j.load
}

func (j *journals) Save(_ context.Context, journal operation.Journal, next operation.Record, _ repo.OperationHold) error {
	j.writes++
	if j.save != nil && j.writes >= j.lost {
		return j.save
	}
	j.held[journal] = next
	return nil
}

func (j *journals) Persist(context.Context, operation.Journal) error { return j.persist }

func (j *journals) History(context.Context) (operation.History, error) {
	var out operation.History
	for _, journal := range slices.SortedFunc(maps.Keys(j.held), func(a, b operation.Journal) int { return strings.Compare(a.Attempt, b.Attempt) }) {
		if journal.Deep() {
			out.Records = append(out.Records, j.held[journal])
		}
	}
	return out, j.history
}

func (j *journals) Acquire(context.Context) (client.Hold, bool, error) {
	if j.busy {
		return nil, true, nil
	}
	return j, false, nil
}
func (*journals) Verify() error  { return nil }
func (*journals) Release() error { return nil }

// noon is a clock that stands still.
type noon struct{}

func (noon) Now() time.Time                           { return time.Date(2026, 12, 24, 12, 0, 0, 7_000_000, time.UTC) }
func (noon) After(time.Duration, func()) client.Alarm { panic("the ledger arms no alarm") }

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
	method, body string
	ledger       journals
	raw, left    bool // not recovered; the caller left before
	identity     *string
	before       string // a recovery asked first, whose answer is not recorded
}

func (a ask) run(t *testing.T) recorded {
	t.Helper()
	held := a.ledger
	held.held = maps.Clone(held.held)
	if held.held == nil {
		held.held = map[operation.Journal]operation.Record{}
	}
	service, err := ledger.New(ledger.Dependencies{SaveObservation: savedObservation, Gate: &sync.Mutex{}, Records: &held, Lease: &held, Clock: noon{}, Log: silent{}})
	if err != nil {
		t.Fatal(err)
	}
	if !a.raw {
		// An empty ledger is recovered, and the held one put in its place.
		given := held
		held = journals{held: map[operation.Journal]operation.Record{}}
		if _, err := service.Recover(context.Background(), ledger.RecoverCommand{}); err != nil {
			t.Fatal(err)
		}
		if _, err := service.RecoverDeep(context.Background(), ledger.RecoverDeepCommand{}); err != nil {
			t.Fatal(err)
		}
		held = given
	}
	identity := "operation"
	if a.method == "read" {
		identity = ""
	}
	if a.before != "" {
		if _, err := served(t, service)["chat.operation.recover"].Handle(context.Background(), envelope.Request{OperationID: "before", Body: json.RawMessage(a.before)}); err != nil {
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
	out, err := served(t, service)["chat.operation."+a.method].Handle(ctx, envelope.Request{RequestID: "request", OperationID: identity, Body: json.RawMessage(a.body)})
	if err != nil {
		return recorded{Status: "unknown", Writes: held.writes}
	}
	return recorded{Status: out.Status, Code: out.Code, Data: string(out.Data), Writes: held.writes}
}

// at is a ledger with one record for each journal.
func at(records map[string]operation.Record) journals {
	held := map[operation.Journal]operation.Record{}
	for attempt, record := range records {
		held[operation.Journal{Attempt: attempt}] = record
	}
	return journals{held: held}
}

func kept(id string, phase operation.Phase, result *operation.Result) operation.Record {
	created := time.Date(2026, 12, 24, 11, 0, 0, 120_000_000, time.UTC)
	out := operation.Record{ID: id, Kind: operation.Readonly, Phase: phase, Created: created, Updated: created.Add(time.Second)}
	if result != nil {
		out.Result, out.HasResult = *result, true
	}
	return out
}

// The answers in testdata are those of the handlers before the typed contract.
func TestTheAnswersAreTheRecordedOnes(t *testing.T) {
	const third = "9d3f1a20-5c6b-4d7e-8f90-1a2b3c4d5e6f"
	full := &operation.Result{State: operation.Completed, Code: "DONE_1", Deltas: 3, Characters: operation.MaxInteger, Attachments: 4, Bytes: 20 << 20, Cleanup: operation.PendingCleanup}
	plain := &operation.Result{State: operation.SendRequested}
	attached := kept(one, operation.Retained, full)
	attached.Kind = operation.Attachment
	alone := func(phase operation.Phase, result *operation.Result) journals {
		return at(map[string]operation.Record{"": kept(one, phase, result)})
	}
	failing := func(held journals, change func(*journals)) journals { change(&held); return held }
	retained := func(change func(*journals)) journals { return failing(alone(operation.Retained, plain), change) }
	intended := func(change func(*journals)) journals { return failing(alone(operation.Intended, nil), change) }
	attempts := at(map[string]operation.Record{
		one:   kept(one, operation.Intended, nil),
		other: kept(other, operation.Retained, full),
		third: kept(third, operation.Prepared, nil),
	})
	two := at(map[string]operation.Record{one: kept(one, operation.Intended, nil), other: kept(other, operation.Intended, nil)})
	none, named := "", "operation"
	attempt := func(id string) string { return `{"attempt":"` + id + `"}` }
	attemptKey := `{"attempt":"` + one + `","operationId":"` + one + `"}`
	later, deep, fresh := `{"deep":false,"fresh":false}`, `{"deep":true,"fresh":false}`, `{"deep":false,"fresh":true}`
	unsaved, unknown := func(j *journals) { j.save = repo.ErrOperationUnsaved }, func(j *journals) { j.save = repo.ErrOperationUnknown }
	cases := map[string]ask{
		"read nothing":            {method: "read", body: `{}`},
		"read prepared":           {method: "read", body: `{}`, ledger: alone(operation.Prepared, nil)},
		"read intended":           {method: "read", body: `{}`, ledger: alone(operation.Intended, nil)},
		"read retained":           {method: "read", body: `{}`, ledger: at(map[string]operation.Record{"": attached})},
		"read acknowledged":       {method: "read", body: `{}`, ledger: alone(operation.Acknowledged, plain)},
		"read an attempt":         {method: "read", body: attempt(other), ledger: attempts},
		"read no attempt":         {method: "read", body: attempt(strings.Repeat("x", 36)), ledger: attempts},
		"read short attempt":      {method: "read", body: attempt("x")},
		"read null attempt":       {method: "read", body: `{"attempt":null}`},
		"read unsafe":             {method: "read", body: `{}`, ledger: failing(alone(operation.Prepared, nil), func(j *journals) { j.load = repo.ErrOperationUnsafe })},
		"read corrupt":            {method: "read", body: `{}`, ledger: failing(alone(operation.Prepared, nil), func(j *journals) { j.load = repo.ErrOperationCorrupt })},
		"read unreadable":         {method: "read", body: `{}`, ledger: failing(alone(operation.Prepared, nil), func(j *journals) { j.load = errors.New("private detail") })},
		"read caller left":        {method: "read", body: `{}`, ledger: alone(operation.Prepared, nil), left: true},
		"read operation ID":       {method: "read", body: `{}`, identity: &named},
		"read field twice":        {method: "read", body: `{"attempt":"` + one + `","attempt":"` + one + `"}`},
		"acknowledge":             {method: "acknowledge", body: key, ledger: at(map[string]operation.Record{"": attached})},
		"acknowledge again":       {method: "acknowledge", body: key, ledger: alone(operation.Acknowledged, plain)},
		"acknowledge again lost":  {method: "acknowledge", body: key, ledger: failing(alone(operation.Acknowledged, plain), func(j *journals) { j.persist = errors.New("private detail") })},
		"acknowledge prepared":    {method: "acknowledge", body: key, ledger: alone(operation.Prepared, nil)},
		"acknowledge nothing":     {method: "acknowledge", body: key},
		"acknowledge another":     {method: "acknowledge", body: `{"operationId":"` + other + `"}`, ledger: alone(operation.Retained, plain)},
		"acknowledge no ID":       {method: "acknowledge", body: `{"operationId":"` + strings.Repeat("x", 36) + `"}`, ledger: alone(operation.Retained, plain)},
		"acknowledge an attempt":  {method: "acknowledge", body: attemptKey, ledger: at(map[string]operation.Record{one: kept(one, operation.Retained, plain)})},
		"acknowledge excluded":    {method: "acknowledge", body: attemptKey, ledger: failing(at(map[string]operation.Record{one: kept(one, operation.Retained, plain)}), func(j *journals) { j.busy = true })},
		"acknowledge unsaved":     {method: "acknowledge", body: key, ledger: retained(unsaved)},
		"acknowledge unknown":     {method: "acknowledge", body: key, ledger: retained(unknown)},
		"acknowledge unrecovered": {method: "acknowledge", body: key, ledger: alone(operation.Retained, plain), raw: true},
		"acknowledge caller left": {method: "acknowledge", body: key, ledger: alone(operation.Retained, plain), left: true},
		"acknowledge unnamed":     {method: "acknowledge", body: key, ledger: alone(operation.Retained, plain), identity: &none},
		"acknowledge empty body":  {method: "acknowledge", body: `{}`, ledger: alone(operation.Retained, plain)},
		"recover nothing":         {method: "recover", body: later, raw: true},
		"recover prepared":        {method: "recover", body: later, ledger: alone(operation.Prepared, nil), raw: true},
		"recover intended":        {method: "recover", body: later, ledger: alone(operation.Intended, nil), raw: true},
		"recover retained":        {method: "recover", body: later, ledger: alone(operation.Retained, full), raw: true},
		"recover acknowledged":    {method: "recover", body: later, ledger: alone(operation.Acknowledged, plain), raw: true},
		"recover twice":           {method: "recover", body: later, ledger: alone(operation.Retained, plain), raw: true, before: later},
		"recover unsaved":         {method: "recover", body: later, ledger: intended(unsaved), raw: true},
		"recover unknown":         {method: "recover", body: later, ledger: intended(unknown), raw: true},
		"recover caller left":     {method: "recover", body: later, ledger: alone(operation.Intended, nil), raw: true, left: true},
		"recover unnamed":         {method: "recover", body: later, ledger: alone(operation.Intended, nil), raw: true, identity: &none},
		"recover half a body":     {method: "recover", body: `{"deep":false}`, ledger: alone(operation.Intended, nil), raw: true},
		"recover fresh":           {method: "recover", body: fresh, ledger: alone(operation.Prepared, nil), raw: true},
		"recover fresh intended":  {method: "recover", body: fresh, ledger: alone(operation.Intended, nil), raw: true},
		"recover deep":            {method: "recover", body: deep, ledger: attempts, raw: true},
		"recover deep nothing":    {method: "recover", body: deep, raw: true},
		"recover deep twice":      {method: "recover", body: deep, ledger: attempts, raw: true, before: deep},
		"recover deep unreadable": {method: "recover", body: deep, ledger: journals{history: errors.New("private detail")}, raw: true},
		"recover deep excluded":   {method: "recover", body: deep, ledger: failing(two, func(j *journals) { j.busy = true }), raw: true},
		"recover deep unsaved":    {method: "recover", body: deep, ledger: failing(two, unsaved), raw: true},
		"recover deep half done":  {method: "recover", body: deep, ledger: failing(two, func(j *journals) { j.save, j.lost = repo.ErrOperationUnsaved, 2 }), raw: true},
		"recover deep left":       {method: "recover", body: deep, ledger: attempts, raw: true, left: true},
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
		method, body string
		phase        operation.Phase
		attempt      string
		recovered    bool
		want         operation.Phase
	}{
		"acknowledge":  {"acknowledge", key, operation.Retained, "", true, operation.Acknowledged},
		"recover":      {"recover", `{"deep":false,"fresh":false}`, operation.Intended, "", false, operation.Retained},
		"recover deep": {"recover", `{"deep":true,"fresh":false}`, operation.Intended, one, false, operation.Retained},
	} {
		for _, before := range []bool{false, true} {
			held := at(nil)
			service, err := ledger.New(ledger.Dependencies{SaveObservation: savedObservation, Gate: &sync.Mutex{}, Records: &held, Lease: &held, Clock: noon{}, Log: silent{}})
			if err != nil {
				t.Fatal(err)
			}
			if test.recovered {
				if _, err := service.Recover(context.Background(), ledger.RecoverCommand{}); err != nil {
					t.Fatal(err)
				}
			}
			journal := operation.Journal{Attempt: test.attempt}
			var result *operation.Result
			if test.phase == operation.Retained {
				result = &operation.Result{State: operation.Completed}
			}
			held.held[journal] = kept(one, test.phase, result)
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			out, err := served(t, service, around(leave, before))["chat.operation."+test.method].Handle(ctx, envelope.Request{OperationID: "operation", Body: json.RawMessage(test.body)})
			if before {
				if err != nil || out.Status != "refused" || out.Code != "CHATGPT_TASK_JOURNAL_FAILED" || held.writes != 0 || held.held[journal].Phase != test.phase {
					t.Error(name, "before", out, err, held.writes)
				}
				continue
			}
			// The server reports an error that is returned as unknown.
			if out != nil || !errors.Is(err, context.Canceled) || held.writes != 1 || held.held[journal].Phase != test.want {
				t.Error(name, out, err, held.writes, held.held[journal].Phase)
			}
		}
	}
}

func savedObservation(context.Context, peer.Observation) error { return nil }
