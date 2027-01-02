package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/interceptors/deadline"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

// identityBody is what every request names: whose call it is.
const identityBody = `{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"9007199254740993","participantId":"participant","turnId":"turn",` +
	`"generation":"18446744073709551615","callId":"call"}`

var testBinding = authority.Binding{
	Identity: authority.Identity{
		OwnerID:   "owner",
		SessionID: "session",
		TaskID:    "task",
		TaskEpoch: 9007199254740993,
	},
	ParticipantID: "participant",
	TurnID:        "turn",
}

// naming adds fields to the identity.
func naming(fields string) string { return strings.TrimSuffix(identityBody, "}") + "," + fields + "}" }

// unused answers every use case that a double does not serve.
type unused struct{}

func (unused) AuthorizeReadDiagnostic(context.Context, workspacesvc.AuthorizeReadDiagnosticQuery) (*workspacesvc.AuthorizeReadDiagnosticResult, error) {
	panic("unexpected diagnostic")
}
func (unused) ReadFile(context.Context, workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error) {
	panic("unexpected read")
}
func (unused) ListEntries(context.Context, workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error) {
	panic("unexpected list")
}
func (unused) SearchFiles(context.Context, workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error) {
	panic("unexpected search")
}
func (unused) ListWorkspaces(context.Context, workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error) {
	panic("unexpected catalogue")
}
func (unused) BootstrapWorkspace(context.Context, workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error) {
	panic("unexpected bootstrap")
}

// useCases are the use cases one exchange may ask, which count their calls.
type useCases struct {
	unused
	calls     int
	entered   func()
	list      func(workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error)
	search    func(workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error)
	catalogue func(workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error)
	bootstrap func(workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error)
}

func (u *useCases) enter() {
	u.calls++
	if u.entered != nil {
		u.entered()
	}
}

func (u *useCases) ListEntries(_ context.Context, query workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error) {
	u.enter()
	return u.list(query)
}

func (u *useCases) SearchFiles(_ context.Context, query workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error) {
	u.enter()
	return u.search(query)
}

func (u *useCases) ListWorkspaces(_ context.Context, query workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error) {
	u.enter()
	return u.catalogue(query)
}

func (u *useCases) BootstrapWorkspace(_ context.Context, query workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error) {
	u.enter()
	return u.bootstrap(query)
}

// answers sets what the use cases of one exchange answer.
type answers func(*useCases)

// failing answers with err.
func failing(err error) answers {
	return func(u *useCases) {
		u.list = func(workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error) { return nil, err }
		u.search = func(workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error) { return nil, err }
		u.catalogue = func(workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error) { return nil, err }
		u.bootstrap = func(workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error) {
			return nil, err
		}
	}
}

// dispatch is a service double for the recorded exchanges. It counts
// admission separately from the answer and can refuse before the answer.
type dispatch func(context.Context, authority.Binding) (workspaces, error)

func (d dispatch) owner(ctx context.Context, expected authority.Binding, staying bool) (workspaces, error) {
	use, err := d(ctx, expected)
	if err != nil {
		var decided *domain.WorkspaceFailure
		if errors.As(err, &decided) {
			return nil, err
		}
		return nil, &workspacesvc.AdmissionError{Cause: err}
	}
	if staying && ctx.Err() != nil {
		return nil, &domain.WorkspaceFailure{
			Code:   "WORKSPACE_REQUEST_CANCELLED",
			Source: "transport",
			Retry:  "never",
		}
	}
	if use == nil {
		return nil, &workspacesvc.AdmissionError{
			Cause:     errUnavailable,
			Selection: true,
		}
	}
	return use, nil
}

func (d dispatch) ReadFile(ctx context.Context, q workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error) {
	use, err := d.owner(ctx, q.Expected, false)
	if err != nil {
		return nil, err
	}
	return use.ReadFile(ctx, q)
}

func (d dispatch) ListEntries(ctx context.Context, q workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error) {
	use, err := d.owner(ctx, q.Expected, false)
	if err != nil {
		return nil, err
	}
	return use.ListEntries(ctx, q)
}

func (d dispatch) SearchFiles(ctx context.Context, q workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error) {
	use, err := d.owner(ctx, q.Expected, false)
	if err != nil {
		return nil, err
	}
	return use.SearchFiles(ctx, q)
}

func (d dispatch) ListWorkspaces(ctx context.Context, q workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error) {
	use, err := d.owner(ctx, q.Expected, true)
	if err != nil {
		return nil, err
	}
	return use.ListWorkspaces(ctx, q)
}

func (d dispatch) BootstrapWorkspace(ctx context.Context, q workspacesvc.BootstrapWorkspaceQuery) (*workspacesvc.BootstrapWorkspaceResult, error) {
	use, err := d.owner(ctx, q.Expected, true)
	if err != nil {
		return nil, err
	}
	return use.BootstrapWorkspace(ctx, q)
}

func (d dispatch) AuthorizeReadDiagnostic(ctx context.Context, q workspacesvc.AuthorizeReadDiagnosticQuery) (*workspacesvc.AuthorizeReadDiagnosticResult, error) {
	use, err := d.owner(ctx, q.Expected, false)
	if err != nil {
		return nil, err
	}
	return use.AuthorizeReadDiagnostic(ctx, q)
}

func (d dispatch) calls() Calls {
	if d == nil {
		return Calls{}
	}
	return Serve(d)
}

type selects func(context.Context) (workspaces, error)

func routed(selected selects) Calls {
	if selected == nil {
		return Calls{}
	}
	return Serve(dispatch(func(ctx context.Context, _ authority.Binding) (workspaces, error) {
		return selected(ctx)
	}))
}

type served func(selects, wire.Context) envelope.Method

func over(method func(Calls, wire.Context) envelope.Method) served {
	return func(selected selects, peer wire.Context) envelope.Method {
		return method(routed(selected), peer)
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
	body       string
	answer     answers
	admit      func() error
	unselected bool // there is no factory
	unowned    bool // the factory knows no owner
	leaves     moment
	request    string // the request ID, when it is not the usual one
	operation  string
	profile    string // of the peer, when it is not the usual one
	admissions int
	calls      int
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
	selected := func(context.Context) (workspaces, error) {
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
		return use, nil
	}
	if e.unselected {
		selected = nil
	}
	if e.leaves == leavesBefore {
		cancel()
	}
	request, peer := envelope.Request{
		RequestID:   "request",
		OperationID: e.operation,
		Body:        json.RawMessage(e.body),
	}, testPeer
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

func outcome(t *testing.T, out *envelope.Outcome, err error) recorded {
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
	return recorded{
		Status: out.Status,
		Code:   out.Code,
		Data:   string(out.Data),
	}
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
		"empty body":               "",
		"empty object":             "{}",
		"cut off":                  strings.TrimSuffix(whole, "}"),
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
	return func() error {
		return &domain.WorkspaceFailure{
			Code:   code,
			Source: source,
			Retry:  "never",
		}
	}
}

// exchanges are what every method meets beside its own answers. whole is its
// request and plain an answer it passes on.
func exchanges(whole string, plain answers) map[string]exchange {
	refusedPath := &domain.AuthorityFailure{
		Code:              "WORKSPACE_PATH_REFUSED",
		Source:            "native-workspace",
		Retry:             "never",
		Stage:             "policy",
		Reason:            "policy_denied",
		DiagnosticBinding: strings.Repeat("c", 64),
	}
	cases := map[string]exchange{
		"cancelled before":       {leaves: leavesBefore},
		"cancelled at admission": {leaves: leavesAtAdmission, admissions: 1, calls: 1},
		"cancelled during": {
			answer:     failing(authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")),
			admissions: 1,
			calls:      1,
		},
		"cancelled during and answered": {leaves: leavesAtAnswer, admissions: 1, calls: 1},
		"old generation": {
			answer:     failing(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")),
			admissions: 1,
			calls:      1,
		},
		"access refused by the use case": {
			answer:     failing(authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")),
			admissions: 1,
			calls:      1,
		},
		"path refused with its reason":   {answer: failing(refusedPath), admissions: 1, calls: 1},
		"use case fails without a class": {answer: failing(errors.New("private detail")), admissions: 1, calls: 1},
		"operation ID":                   {operation: "operation"},

		"no factory":                  {unselected: true},
		"no owner":                    {unowned: true, admissions: 1},
		"access refused at admission": {admit: refuses("AUTHORITY_CAPABILITY_DENIED", "task-grant"), admissions: 1},
		"refused at admission inside an error": {
			admit:      func() error { return fmt.Errorf("wrapped: %w", refuses("AUTHORITY_EXPIRED", "task-grant")()) },
			admissions: 1,
		},
		"admission unknown": {admit: func() error { return errors.New("no answer") }, admissions: 1},
		"admission fails in another vocabulary": {
			admit:      func() error { return failure.New(failure.Refused, "elsewhere") },
			admissions: 1,
		},
		"admission that may be repeated": {
			admit: func() error {
				return &domain.WorkspaceFailure{
					Code:   "AUTHORITY_TASK_MISMATCH",
					Source: "task-grant",
					Retry:  "later",
				}
			},
			admissions: 1,
		},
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
		cases[name] = exchange{
			body:       whole,
			answer:     answer,
			admissions: 1,
			calls:      1,
		}
	}
	return cases
}

// refusedBodies are exchanges that end before any admission.
func refusedBodies(plain answers, bodies map[string]string) map[string]exchange {
	cases := map[string]exchange{}
	for name, body := range bodies {
		cases[name] = exchange{
			body:   body,
			answer: plain,
		}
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

// typedCall is one method of the service with a body it admits.
type typedCall struct {
	name  string
	body  string
	serve func(map[string]rpc.Method) served
}

func typedCalls() []typedCall {
	return []typedCall{
		{"computer.workspace.read", wholeBody, func(m map[string]rpc.Method) served { return over(Read(m)) }},
		{"computer.workspace.list", listBody, func(m map[string]rpc.Method) served { return over(List(m)) }},
		{"computer.workspace.search", searchBody, func(m map[string]rpc.Method) served { return over(Search(m)) }},
		{"computer.workspace.catalogue", identityBody, func(m map[string]rpc.Method) served { return over(Catalogue(m)) }},
		{"computer.workspace.bootstrap", bootstrapBody, func(m map[string]rpc.Method) served { return over(Bootstrap(m)) }},
	}
}

// inBubble runs a test on a clock that moves only while the test waits.
func inBubble(test func(*testing.T)) func(*testing.T) {
	return func(t *testing.T) { synctest.Test(t, test) }
}

// limited is the interceptor that gives a call limit, with after inside it.
func limited(t *testing.T, limit time.Duration, after connect.ServerInterceptor) []connect.ServerInterceptor {
	t.Helper()
	bounded, err := deadline.New(deadline.Policy{Default: limit})
	if err != nil {
		t.Fatal(err)
	}
	return []connect.ServerInterceptor{bounded, after}
}

// around is an interceptor that does one thing with a call. next goes on with
// the call under a context.
func around(do func(ctx context.Context, next func(context.Context) error) error) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			return do(ctx, func(ctx context.Context) error { return next(ctx, spec, stream) })
		}
	}
}

// kept is the answer testdata has for a case of the method named outer.
func kept(t *testing.T, outer, name string) recorded {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + strings.TrimPrefix(outer, "computer.workspace.") + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]recorded
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	answer, ok := golden[name]
	if !ok {
		t.Fatalf("%s has no record %q", outer, name)
	}
	return answer
}

// A method that cannot hold the request is found when it is opened, not when it
// is called.
func TestAMethodThatCannotHoldTheRequestIsNotServed(t *testing.T) {
	methods := opened(t)
	List(methods)
	methods["computer.workspace.list"] = methods["computer.workspace.search"]
	defer func() {
		if recover() == nil {
			t.Error("served")
		}
	}()
	List(methods)
}

// A call that ends in an interceptor, before its method got the request, is
// refused as one whose caller left before it: no lease is taken and no use case
// asked, whoever ended it.
func TestACallThatEndedInAnInterceptorIsRefusedBeforeAdmission(t *testing.T) {
	calls := typedCalls()
	if len(calls) != workspaceMethods().Len() {
		t.Fatalf("%d calls of %d methods", len(calls), workspaceMethods().Len())
	}
	for how, interceptors := range map[string]func(leave func()) []connect.ServerInterceptor{
		"the caller leaves": func(leave func()) []connect.ServerInterceptor {
			return []connect.ServerInterceptor{around(func(ctx context.Context, next func(context.Context) error) error {
				leave()
				return next(ctx)
			})}
		},
		"the caller leaves a queue": func(leave func()) []connect.ServerInterceptor {
			return []connect.ServerInterceptor{around(func(context.Context, func(context.Context) error) error {
				leave()
				return errors.New("left the queue")
			})}
		},
		"the limit of deadline ends": func(func()) []connect.ServerInterceptor {
			return limited(t, time.Second, around(func(ctx context.Context, next func(context.Context) error) error {
				<-ctx.Done()
				return next(ctx)
			}))
		},
		"another limit ends and the interceptor gives up": func(func()) []connect.ServerInterceptor {
			return []connect.ServerInterceptor{around(func(ctx context.Context, _ func(context.Context) error) error {
				own, end := context.WithTimeout(ctx, 0)
				defer end()
				return fmt.Errorf("the queue: %w", own.Err())
			})}
		},
		"another limit ends and the interceptor goes on": func(func()) []connect.ServerInterceptor {
			return []connect.ServerInterceptor{around(func(ctx context.Context, next func(context.Context) error) error {
				own, end := context.WithTimeout(ctx, 0)
				defer end()
				return next(own)
			})}
		},
		"the interceptor cancels a context of its own": func(func()) []connect.ServerInterceptor {
			return []connect.ServerInterceptor{around(func(ctx context.Context, next func(context.Context) error) error {
				own, end := context.WithCancel(ctx)
				end()
				return next(own)
			})}
		},
	} {
		for _, call := range calls {
			t.Run(call.name+" when "+how, inBubble(func(t *testing.T) {
				ctx, leave := context.WithCancel(context.Background())
				defer leave()
				admissions, use := 0, &useCases{}
				failing(errors.New("asked"))(use)
				method := call.serve(opened(t, interceptors(leave)...))(func(context.Context) (workspaces, error) {
					admissions++
					return use, nil
				}, testPeer)
				out, err := method.Handle(ctx, envelope.Request{
					RequestID: "request",
					Body:      json.RawMessage(call.body),
				})
				if admissions != 0 || use.calls != 0 {
					t.Errorf("%d admissions, %d calls", admissions, use.calls)
				}
				if got, want := outcome(t, out, err), kept(t, call.name, "cancelled before"); got != want {
					t.Errorf("got  %+v (%v)\nwant %+v", got, err, want)
				}
			}))
		}
	}
}

// Only the end of a call is told as the caller's leaving: an interceptor that
// fails for a reason of its own leaves the outcome unknown.
func TestAnInterceptorsOwnFailureIsNoDeparture(t *testing.T) {
	broken := errors.New("broken")
	for _, call := range typedCalls() {
		method := call.serve(opened(t, around(func(context.Context, func(context.Context) error) error { return broken })))(
			func(context.Context) (workspaces, error) { panic("asked") }, testPeer)
		out, err := method.Handle(context.Background(), envelope.Request{
			RequestID: "request",
			Body:      json.RawMessage(call.body),
		})
		if outcome(t, out, err).Status != "unknown" || !errors.Is(err, broken) {
			t.Errorf("%s: %+v, %v", call.name, out, err)
		}
	}
}

// Once the method has its request, the end of a call is answered by the rule of
// the method and never as a departure: it may have acted.
func TestACallThatEndsWhileItsMethodRunsKeepsTheMethodsAnswer(t *testing.T) {
	unknown := recorded{Status: "unknown"}
	for _, call := range typedCalls() {
		if call.name != "computer.workspace.read" && call.name != "computer.workspace.list" {
			continue
		}
		for name, test := range map[string]struct {
			interceptors []connect.ServerInterceptor
			atAdmission  bool // the call ends while the lease is taken
			stays        bool // the caller does not leave
			calls        int
			code         string // of an unknown outcome
			want         recorded
		}{
			"the use case is cancelled": {calls: 1, want: kept(t, call.name, "use case fails without a class")},
			"the lease is cancelled":    {atAdmission: true, code: "computer_workspace_unknown", want: unknown},
			"the interceptor no longer waits": {
				calls: 1,
				want:  unknown,
				interceptors: []connect.ServerInterceptor{around(func(ctx context.Context, next func(context.Context) error) error {
					_ = next(ctx)
					return ctx.Err()
				})},
			},
			"the limit of deadline ends": {
				calls: 1,
				stays: true,
				want:  unknown,
				interceptors: limited(t, time.Second, around(func(ctx context.Context, next func(context.Context) error) error {
					err := next(ctx)
					<-ctx.Done()
					return err
				})),
			},
		} {
			t.Run(call.name+" when "+name, inBubble(func(t *testing.T) {
				ctx, leave := context.WithCancel(context.Background())
				defer leave()
				entered := func() {
					if !test.stays {
						leave()
					}
				}
				use := &useCases{entered: entered}
				failing(context.Canceled)(use)
				reads := &readUse{answer: func(context.Context, workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error) {
					entered()
					return nil, context.Canceled
				}}
				admissions := 0
				method := call.serve(opened(t, test.interceptors...))(func(ctx context.Context) (workspaces, error) {
					admissions++
					if test.atAdmission {
						leave()
						return nil, ctx.Err()
					}
					if call.name == "computer.workspace.read" {
						return reads, nil
					}
					return use, nil
				}, testPeer)
				out, err := method.Handle(ctx, envelope.Request{
					RequestID: "request",
					Body:      json.RawMessage(call.body),
				})
				if admissions != 1 || use.calls+reads.calls != test.calls {
					t.Errorf("%d admissions, %d calls", admissions, use.calls+reads.calls)
				}
				if got := outcome(t, out, err); got != test.want {
					t.Errorf("got  %+v (%v)\nwant %+v", got, err, test.want)
				}
				if test.code != "" && (err == nil || !strings.Contains(err.Error(), test.code)) {
					t.Errorf("error %v, want %s", err, test.code)
				}
			}))
		}
	}
}

// The server tells of each reply once, whether the call was answered or refused.
// It has no recovery of its own: a panic passes through the contract and the
// server as it is, with no reply and nothing told of one.
func TestATypedCallIsRepliedToOnceAndHidesNoPanic(t *testing.T) {
	type private struct {
		detail string
	}
	for _, call := range typedCalls() {
		for _, how := range []string{"answered", "refused", "panicked"} {
			t.Run(call.name+" "+how, func(t *testing.T) {
				use := &useCases{}
				lists(func(*workspacesvc.ListEntriesResult) {})(use)
				finds(func(*workspacesvc.SearchFilesResult) {})(use)
				catalogues(func(*workspacesvc.ListWorkspacesResult) {})(use)
				bootstraps(func(*workspacesvc.BootstrapWorkspaceResult) {})(use)
				reads := &readUse{answer: gives(func(*workspacesvc.ReadFileResult) {})}
				method := call.serve(opened(t))(func(context.Context) (workspaces, error) {
					switch {
					case how == "panicked":
						panic(private{"detail"})
					case how == "refused":
						return nil, refuses("AUTHORITY_EXPIRED", "task-grant")()
					case call.name == "computer.workspace.read":
						return reads, nil
					}
					return use, nil
				}, testPeer)
				var told []bool
				method.AfterReply = func(_ envelope.Request, ok bool) { told = append(told, ok) }
				server, err := desktopserver.New(desktopserver.Config{
					BuildID:    "build",
					ProfileID:  testPeer.ProfileId,
					Generation: testPeer.BackendGeneration,
					Methods:    map[string]envelope.Method{call.name: method},
				})
				if err != nil {
					t.Fatal(err)
				}
				var input, output bytes.Buffer
				for i, request := range []wire.Request{
					{
						Method: "core.handshake",
						Params: wire.Call{Body: json.RawMessage(`{"protocolMajor":2,"protocolMinor":0,"buildId":"build","profileId":"test"}`)},
					},
					{
						Method: call.name,
						Params: wire.Call{
							Context: &testPeer,
							Body:    json.RawMessage(call.body),
						},
					},
				} {
					request.Jsonrpc, request.Id = "2.0", seq(uint64(i+1))
					encoded, err := json.Marshal(request)
					if err != nil {
						t.Fatal(err)
					}
					if err := ipc.WriteFrame(&input, encoded); err != nil {
						t.Fatal(err)
					}
				}
				panicked := func() (value any) {
					defer func() { value = recover() }()
					if err := server.Serve(context.Background(), io.NopCloser(&input), readWriter{Writer: &output}); err != nil {
						t.Error(err)
					}
					return nil
				}()
				replies := 0
				for output.Len() > 0 {
					if _, err := ipc.ReadFrame(&output); err != nil {
						t.Fatal(err)
					}
					replies++
				}
				switch how {
				case "panicked":
					if panicked != (private{"detail"}) || len(told) != 0 || replies != 1 {
						t.Errorf("panic %v, told %v, %d replies", panicked, told, replies)
					}
				default:
					if panicked != nil || len(told) != 1 || told[0] != (how == "answered") || replies != 2 {
						t.Errorf("panic %v, told %v, %d replies", panicked, told, replies)
					}
				}
			})
		}
	}
}
