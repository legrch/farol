package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/transport/desktop"
)

// identityBody is what every request names: whose call it is.
const identityBody = `{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"9007199254740993","participantId":"participant","turnId":"turn",` +
	`"generation":"18446744073709551615","callId":"call"}`

// naming adds fields to the identity.
func naming(fields string) string { return strings.TrimSuffix(identityBody, "}") + "," + fields + "}" }

// useCases are the use cases one exchange may ask, which count their calls. The
// nil service serves no other call.
type useCases struct {
	*workspacesvc.Service
	calls     int
	entered   func()
	list      func(workspacesvc.ListQuery) (*workspacesvc.ListResult, error)
	search    func(workspacesvc.SearchQuery) (*workspacesvc.SearchResult, error)
	catalogue func(workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error)
	bootstrap func(workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error)
}

func (u *useCases) enter() {
	u.calls++
	if u.entered != nil {
		u.entered()
	}
}

func (u *useCases) List(_ context.Context, query workspacesvc.ListQuery) (*workspacesvc.ListResult, error) {
	u.enter()
	return u.list(query)
}

func (u *useCases) Search(_ context.Context, query workspacesvc.SearchQuery) (*workspacesvc.SearchResult, error) {
	u.enter()
	return u.search(query)
}

func (u *useCases) Catalogue(_ context.Context, query workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error) {
	u.enter()
	return u.catalogue(query)
}

func (u *useCases) Bootstrap(_ context.Context, query workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error) {
	u.enter()
	return u.bootstrap(query)
}

// answers sets what the use cases of one exchange answer.
type answers func(*useCases)

// failing answers with err, and with nothing when err is nil.
func failing(err error) answers {
	return func(u *useCases) {
		u.list = func(workspacesvc.ListQuery) (*workspacesvc.ListResult, error) { return nil, err }
		u.search = func(workspacesvc.SearchQuery) (*workspacesvc.SearchResult, error) { return nil, err }
		u.catalogue = func(workspacesvc.CatalogueQuery) (*workspacesvc.CatalogueResult, error) { return nil, err }
		u.bootstrap = func(workspacesvc.BootstrapQuery) (*workspacesvc.BootstrapResult, error) { return nil, err }
	}
}

// selects is the factory of any method: it takes the lease of one operation.
type selects func(context.Context) (*workspacect.Contract, error)

// served is a method of the desktop, whatever its request.
type served func(selects, wire.Context) desktop.Method

func over[Request any, Factory ~func(context.Context, Request) (*workspacect.Contract, error)](method func(Factory, wire.Context) desktop.Method) served {
	return func(selected selects, peer wire.Context) desktop.Method {
		if selected == nil {
			return method(nil, peer)
		}
		return method(func(ctx context.Context, _ Request) (*workspacect.Contract, error) { return selected(ctx) }, peer)
	}
}

// moment is when the caller leaves an exchange.
type moment int

const (
	stays moment = iota
	leavesBefore
	leavesAtAdmission
	leavesAtAnswer
)

// exchange is one call of a method. admissions and calls are how often the
// factory and the use case must have been asked.
type exchange struct {
	body              string
	answer            answers
	admit             func() error
	unselected        bool // there is no factory
	unowned           bool // the factory knows no owner
	leaves            moment
	request           string // the request ID, when it is not the usual one
	operation         string
	profile           string // of the peer, when it is not the usual one
	admissions, calls int
}

func (e exchange) run(t *testing.T, serve served) recorded {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	use := &useCases{}
	e.answer(use)
	if e.leaves == leavesAtAnswer {
		use.entered = cancel
	}
	admissions := 0
	selected := func(context.Context) (*workspacect.Contract, error) {
		admissions++
		if e.leaves == leavesAtAdmission {
			cancel()
		}
		if e.admit != nil {
			return nil, e.admit()
		}
		if e.unowned {
			return nil, nil
		}
		return workspacect.New(use), nil
	}
	if e.unselected {
		selected = nil
	}
	if e.leaves == leavesBefore {
		cancel()
	}
	request, peer := desktop.Request{RequestID: "request", OperationID: e.operation, Body: json.RawMessage(e.body)}, testPeer
	if e.request != "" {
		request.RequestID = e.request
	}
	if e.profile != "" {
		peer.ProfileId = e.profile
	}
	out, err := serve(selected, peer).Handle(ctx, request)
	if admissions != e.admissions || use.calls != e.calls {
		t.Errorf("%d admissions and %d calls, want %d and %d", admissions, use.calls, e.admissions, e.calls)
	}
	got := outcome(t, out, err)
	// A long answer is kept by its digest.
	if len(got.Data) > 4096 {
		got.Data = fmt.Sprintf("sha256 %x of %d bytes", sha256.Sum256([]byte(got.Data)), len(got.Data))
	}
	return got
}

type recorded struct {
	Status string `json:"status"`
	Code   string `json:"code"`
	Data   string `json:"data"`
}

func outcome(t *testing.T, out *desktop.Outcome, err error) recorded {
	t.Helper()
	// The server says of a handler's error, whatever it is, that the outcome is
	// unknown.
	if err != nil {
		if out != nil {
			t.Errorf("an error with the answer %+v", out)
		}
		return recorded{Status: "unknown"}
	}
	if out.RefusalReason != "" || out.NativeRefusalReason != "" {
		t.Errorf("another explanation: %+v", out)
	}
	return recorded{Status: out.Status, Code: out.Code, Data: string(out.Data)}
}

// matchRecords compares each case with the answer kept under its name in
// testdata. The handler before the typed contract gave those answers.
func matchRecords[Case any](t *testing.T, file string, cases map[string]Case, run func(*testing.T, Case) recorded) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]recorded
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	if len(cases) != len(golden) {
		t.Errorf("%d cases and %d records", len(cases), len(golden))
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			got := run(t, test)
			if want, ok := golden[name]; !ok || got != want {
				encoded, _ := json.Marshal(got)
				t.Errorf("record %v\ngot  %s\nwant %+v", ok, encoded, want)
			}
		})
	}
}

// foreignBodies are bodies that are not the request whole, by what is wrong.
func foreignBodies(whole string) map[string]string {
	replaced := func(old, by string) string { return strings.Replace(whole, old, by, 1) }
	return map[string]string{
		"empty body": "", "empty object": "{}", "cut off": strings.TrimSuffix(whole, "}"),
		"unknown field":            replaced(`"callId"`, `"root":"/private","callId"`),
		"null for a string":        replaced(`"owner"`, "null"),
		"name in snake case":       replaced("ownerId", "owner_id"),
		"both spellings of a name": replaced(`"ownerId"`, `"owner_id":"owner","ownerId"`),
		"name in another case":     replaced("ownerId", "OwnerId"),
		"number for a string":      replaced(`"owner"`, "7"),
		"number for a decimal":     replaced(`"9007199254740993"`, "9007199254740993"),
		"decimal past its range":   replaced("9007199254740993", "18446744073709551616"),
		"decimal with a sign":      replaced("9007199254740993", "+1"),
		"field given twice":        replaced(`"ownerId"`, `"ownerId":"other","ownerId"`),
	}
}

func refuses(code, source string) func() error {
	return func() error { return &workspacect.Failure{Code: code, Source: source, Retry: "never"} }
}

// exchanges are what every method meets beside its own answers. whole is its
// request and plain an answer it passes on.
func exchanges(whole string, plain answers) map[string]exchange {
	refusedPath := &authority.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: "policy", Reason: "policy_denied", DiagnosticBinding: strings.Repeat("c", 64)}
	cases := map[string]exchange{
		"cancelled before":               {leaves: leavesBefore},
		"cancelled at admission":         {leaves: leavesAtAdmission, admissions: 1, calls: 1},
		"cancelled during":               {answer: failing(authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")), admissions: 1, calls: 1},
		"cancelled during and answered":  {leaves: leavesAtAnswer, admissions: 1, calls: 1},
		"old generation":                 {answer: failing(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")), admissions: 1, calls: 1},
		"access refused by the use case": {answer: failing(authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")), admissions: 1, calls: 1},
		"path refused with its reason":   {answer: failing(refusedPath), admissions: 1, calls: 1},
		"use case fails without a class": {answer: failing(errors.New("private detail")), admissions: 1, calls: 1},
		"use case returns nothing":       {answer: failing(nil), admissions: 1, calls: 1},
		"operation ID":                   {operation: "operation"},

		"no factory":                            {unselected: true},
		"no owner":                              {unowned: true, admissions: 1},
		"access refused at admission":           {admit: refuses("AUTHORITY_CAPABILITY_DENIED", "task-grant"), admissions: 1},
		"refused at admission inside an error":  {admit: func() error { return fmt.Errorf("wrapped: %w", refuses("AUTHORITY_EXPIRED", "task-grant")()) }, admissions: 1},
		"admission unknown":                     {admit: func() error { return errors.New("no answer") }, admissions: 1},
		"admission fails in another vocabulary": {admit: func() error { return failure.New(failure.Refused, "elsewhere") }, admissions: 1},
		"admission that may be repeated": {admit: func() error {
			return &workspacect.Failure{Code: "AUTHORITY_TASK_MISMATCH", Source: "task-grant", Retry: "later"}
		}, admissions: 1},
		"admission outside the wire": {admit: refuses("AUTHORITY_TASK_MISMATCH", "a private source"), admissions: 1},
	}
	for name, body := range foreignBodies(whole) {
		cases[name] = exchange{body: body}
	}
	return completed(cases, whole, plain)
}

// answered are exchanges the use case answers: one admission and one call each.
func answered(whole string, given map[string]answers) map[string]exchange {
	cases := map[string]exchange{}
	for name, answer := range given {
		cases[name] = exchange{body: whole, answer: answer, admissions: 1, calls: 1}
	}
	return cases
}

// refusedBodies are exchanges that end before any admission.
func refusedBodies(plain answers, bodies map[string]string) map[string]exchange {
	cases := map[string]exchange{}
	for name, body := range bodies {
		cases[name] = exchange{body: body, answer: plain}
	}
	return cases
}

// completed gives the cases that name no body or answer the usual ones.
func completed(cases map[string]exchange, whole string, plain answers) map[string]exchange {
	for name, test := range cases {
		if test.body == "" && name != "empty body" {
			test.body = whole
		}
		if test.answer == nil {
			test.answer = plain
		}
		cases[name] = test
	}
	return cases
}

func joined(tables ...map[string]exchange) map[string]exchange {
	all := map[string]exchange{}
	for _, table := range tables {
		maps.Copy(all, table)
	}
	return all
}

// crossed changes one field of the identity an answer carries.
func crossed(answer any, field string) {
	value := reflect.ValueOf(answer).Elem().FieldByName(field)
	if value.Kind() == reflect.String {
		value.SetString(value.String() + "-crossed")
	} else {
		value.SetUint(value.Uint() ^ 1)
	}
}

// identityFields are the fields of an answer that repeat the request's identity.
var identityFields = []string{"OwnerID", "SessionID", "TaskID", "TaskEpoch", "ParticipantID", "TurnID", "Generation", "CallID"}
