package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

var testPeer = wire.Context{ProfileId: "test", BackendGeneration: "generation"}

// open binds the read on a registry of its own.
func open(t *testing.T, interceptors ...connect.ServerInterceptor) func(workspacect.Factory[workspacect.ReadRequest], wire.Context) desktop.Method {
	t.Helper()
	return Read(opened(t, interceptors...))
}

// readUse is the use case, which counts its calls. The nil service serves no
// other call.
type readUse struct {
	*workspacesvc.Service
	calls  int
	asked  workspacesvc.ReadQuery
	answer func(context.Context, workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error)
}

func (u *readUse) Read(ctx context.Context, query workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error) {
	u.calls++
	u.asked = query
	return u.answer(ctx, query)
}

type readAnswer = func(context.Context, workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error)

// gives answers with what fill adds to the identity that was asked for.
func gives(fill func(*workspacesvc.ReadResult)) readAnswer {
	return func(_ context.Context, q workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error) {
		out := &workspacesvc.ReadResult{OwnerID: q.OwnerID, SessionID: q.SessionID, TaskID: q.TaskID, TaskEpoch: q.TaskEpoch, ParticipantID: q.ParticipantID,
			TurnID: q.TurnID, Generation: q.Generation, CallID: q.CallID, WorkspaceID: q.WorkspaceID, RelativePath: q.RelativePath, Text: "text", Bytes: 4}
		fill(out)
		return out, nil
	}
}

func fails(err error) readAnswer {
	return func(context.Context, workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error) { return nil, err }
}

const wholeBody = `{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"9007199254740993","participantId":"participant","turnId":"turn",` +
	`"generation":"18446744073709551615","callId":"call","workspaceId":"workspace","relativePath":"note.md"}`

func partBody(offset, length string) string {
	return strings.TrimSuffix(wholeBody, "}") + `,"range":{"offset":` + offset + `,"length":` + length + `}}`
}

// readCase is one read. admissions and calls are how often the factory and the
// use case must have been asked.
type readCase struct {
	body              string
	answer            readAnswer
	admit             func() error
	factory           func(workspacect.Factory[workspacect.ReadRequest]) workspacect.Factory[workspacect.ReadRequest]
	cancelled         bool
	interrupted       bool // the use case answers after its caller left
	admissions, calls int
}

func readCases() map[string]readCase {
	digestA, digestB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	plain := gives(func(*workspacesvc.ReadResult) {})
	pages := func(offset, size uint64, next *uint64) readAnswer {
		return gives(func(out *workspacesvc.ReadResult) {
			out.Page = &workspacesvc.Page{Offset: offset, Size: size, NextOffset: next}
		})
	}
	four, most := uint64(4), uint64(math.MaxUint64)
	path := func(reason string) readAnswer {
		return fails(&authority.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: "policy", Reason: reason, DiagnosticBinding: strings.Repeat("c", 64)})
	}
	cases := map[string]readCase{
		"whole file": {body: wholeBody, admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) {
			out.Text, out.Bytes, out.SHA256 = "🌊 <a href=\"x\"> & \u2028\t\n", 25, digestA
		})},
		"whole file with its digest": {body: wholeBody, admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) { out.SHA256, out.FileSHA256 = digestA, digestB })},
		"first part":                 {body: partBody(`"0"`, "4"), admissions: 1, calls: 1, answer: pages(0, 9, &four)},
		"last part": {body: partBody(`"4"`, "4"), admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) {
			out.FileSHA256, out.Page = digestB, &workspacesvc.Page{Offset: 4, Size: 8}
		})},
		"empty file from its start": {body: partBody(`"0"`, "4"), admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) {
			out.Text, out.Bytes, out.Page = "", 0, &workspacesvc.Page{}
		})},
		"largest numbers": {body: partBody(`"18446744073709551615"`, "262144"), admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) {
			out.Bytes, out.Page = most, &workspacesvc.Page{Offset: most, Size: most, NextOffset: &most}
		})},
		"length spelled as a real number": {body: partBody(`"0"`, "40e-1"), admissions: 1, calls: 1, answer: pages(0, 9, &four)},

		"cancelled before":              {body: wholeBody, cancelled: true, answer: plain},
		"cancelled during":              {body: wholeBody, admissions: 1, calls: 1, answer: fails(authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace"))},
		"cancelled during and answered": {body: wholeBody, admissions: 1, calls: 1, interrupted: true, answer: plain},
		"old generation": {body: wholeBody, admissions: 1, calls: 1,
			answer: fails(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy"))},
		"access refused at admission":        {body: wholeBody, admissions: 1, answer: plain, admit: refuses("AUTHORITY_CAPABILITY_DENIED", "task-grant")},
		"access refused by the use case":     {body: partBody(`"0"`, "4"), admissions: 1, calls: 1, answer: fails(authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant"))},
		"path refused with its reason":       {body: wholeBody, admissions: 1, calls: 1, answer: path("policy_denied")},
		"path refused with a private reason": {body: wholeBody, admissions: 1, calls: 1, answer: path("/private/path")},
		"use case fails without a class":     {body: wholeBody, admissions: 1, calls: 1, answer: fails(errors.New("private detail"))},
		"use case returns nothing":           {body: wholeBody, admissions: 1, calls: 1, answer: fails(nil)},
		"answer over the frame": {body: wholeBody, admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) {
			out.Text, out.Bytes = strings.Repeat("<", 262144), 262144
		})},
		"crossed answer":          {body: wholeBody, admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) { out.CallID = "another" })},
		"answer outside the wire": {body: wholeBody, admissions: 1, calls: 1, answer: gives(func(out *workspacesvc.ReadResult) { out.SHA256 = "no digest" })},

		"no factory": {body: wholeBody, answer: plain, factory: func(workspacect.Factory[workspacect.ReadRequest]) workspacect.Factory[workspacect.ReadRequest] {
			return nil
		}},
		"no owner": {body: wholeBody, admissions: 1, answer: plain, factory: func(count workspacect.Factory[workspacect.ReadRequest]) workspacect.Factory[workspacect.ReadRequest] {
			return func(ctx context.Context, op workspacect.ReadRequest) (*workspacect.Contract, error) {
				_, err := count(ctx, op)
				return nil, err
			}
		}},
		"admission unknown":                     {body: wholeBody, admissions: 1, answer: plain, admit: func() error { return errors.New("no answer") }},
		"admission fails in another vocabulary": {body: wholeBody, admissions: 1, answer: plain, admit: func() error { return failure.New(failure.Refused, "elsewhere") }},
		"admission that may be repeated": {body: wholeBody, admissions: 1, answer: plain, admit: func() error {
			return &workspacect.Failure{Code: "AUTHORITY_TASK_MISMATCH", Source: "task-grant", Retry: "later"}
		}},
		"admission outside the wire": {body: wholeBody, admissions: 1, answer: plain, admit: refuses("AUTHORITY_TASK_MISMATCH", "a private source")},
	}
	bodies := foreignBodies(wholeBody)
	bodies["null for the range"] = strings.Replace(wholeBody, `"note.md"`, `"note.md","range":null`, 1)
	bodies["no path"] = strings.Replace(wholeBody, "note.md", "", 1)
	bodies["length of nothing"] = partBody(`"0"`, "0")
	bodies["length under its bound"] = partBody(`"0"`, "3")
	bodies["length over its bound"] = partBody(`"0"`, "262145")
	bodies["length with a fraction"] = partBody(`"0"`, "4.5")
	bodies["offset as a number"] = partBody("0", "4")
	bodies["unknown field in the range"] = partBody(`"0","from":"1"`, "4")
	for name, body := range bodies {
		cases[name] = readCase{body: body, answer: plain}
	}
	return cases
}

func (c readCase) run(t *testing.T, serve func(workspacect.Factory[workspacect.ReadRequest], wire.Context) desktop.Method) recorded {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	use := &readUse{answer: func(ctx context.Context, query workspacesvc.ReadQuery) (*workspacesvc.ReadResult, error) {
		if c.interrupted {
			cancel()
		}
		return c.answer(ctx, query)
	}}
	admissions := 0
	var resolve workspacect.Factory[workspacect.ReadRequest] = func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) {
		admissions++
		if c.admit != nil {
			return nil, c.admit()
		}
		return workspacect.New(use), nil
	}
	if c.factory != nil {
		resolve = c.factory(resolve)
	}
	if c.cancelled {
		cancel()
	}
	out, err := serve(resolve, testPeer).Handle(ctx, desktop.Request{RequestID: "request", Body: json.RawMessage(c.body)})
	if admissions != c.admissions || use.calls != c.calls {
		t.Errorf("%d admissions and %d calls, want %d and %d", admissions, use.calls, c.admissions, c.calls)
	}
	return outcome(t, out, err)
}

// Every answer is byte for byte the one the desktop had before the typed
// contract served it: the handler it replaced gave these same records.
func TestReadGivesTheRecordedAnswers(t *testing.T) {
	serve := open(t)
	matchRecords(t, "read.json", readCases(), func(t *testing.T, c readCase) recorded { return c.run(t, serve) })
}

// The use case is asked for exactly what the body named.
func TestReadAsksTheUseCaseForTheWholeRequest(t *testing.T) {
	use := &readUse{answer: gives(func(*workspacesvc.ReadResult) {})}
	resolve := func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) {
		return workspacect.New(use), nil
	}
	out, err := open(t)(resolve, testPeer).Handle(context.Background(), desktop.Request{RequestID: "request", Body: json.RawMessage(partBody(`"7"`, "2.62144e5"))})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	if use.asked.Range == nil || *use.asked.Range != (workspacesvc.Range{Offset: 7, Length: 262144}) {
		t.Fatalf("range %+v", use.asked.Range)
	}
	use.asked.Range = nil
	if want := (workspacesvc.ReadQuery{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993, ParticipantID: "participant", TurnID: "turn",
		Generation: math.MaxUint64, CallID: "call", WorkspaceID: "workspace", RelativePath: "note.md"}); use.asked != want {
		t.Fatalf("asked %+v", use.asked)
	}
}

// An interceptor of the registry runs once around a read. One that refuses
// leaves nothing asked, and its error, which no module classified, is unknown.
func TestReadRunsOnceInsideTheSharedInterceptors(t *testing.T) {
	entered := 0
	var stop error
	method := open(t, func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			entered++
			if spec.Procedure != computerv1connect.WorkspaceServiceReadProcedure {
				t.Errorf("entered for %s", spec.Procedure)
			}
			if stop != nil {
				return stop
			}
			return next(ctx, spec, stream)
		}
	})
	if got := readCases()["whole file"].run(t, method); got.Status != "ok" || entered != 1 {
		t.Fatalf("%s after %d entries", got.Status, entered)
	}
	if got := readCases()["access refused by the use case"].run(t, method); got.Status != "refused" || entered != 2 {
		t.Fatalf("%s after %d entries", got.Status, entered)
	}
	stop = errors.New("stopped")
	held := readCases()["whole file"]
	held.admissions, held.calls = 0, 0
	if got := held.run(t, method); got.Status != "unknown" || entered != 3 {
		t.Fatalf("%s after %d entries", got.Status, entered)
	}
	// A body that was not admitted enters nothing.
	if got := readCases()["unknown field"].run(t, method); got.Code != "invalid_read_request" || entered != 3 {
		t.Fatalf("%s after %d entries", got.Code, entered)
	}
}

// Called without the adapter, the service has no lease to take and reads
// nothing.
func TestReadRefusesACallWithoutItsCaller(t *testing.T) {
	if out, err := (service{}).Read(context.Background(), nil); out != nil || !errors.Is(err, errUnasked) {
		t.Fatal(out, err)
	}
}
