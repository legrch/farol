package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
)

var testPeer = wire.Context{ProfileId: "test", BackendGeneration: "generation"}

// open binds the read on a registry of its own.
func open(t *testing.T, interceptors ...connect.ServerInterceptor) func(workspacect.Factory[workspacect.ReadRequest], wire.Context) envelope.Method {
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

func (c readCase) run(t *testing.T, serve func(workspacect.Factory[workspacect.ReadRequest], wire.Context) envelope.Method) recorded {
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
	out, err := serve(resolve, testPeer).Handle(ctx, envelope.Request{RequestID: "request", Body: json.RawMessage(c.body)})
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
	out, err := open(t)(resolve, testPeer).Handle(context.Background(), envelope.Request{RequestID: "request", Body: json.RawMessage(partBody(`"7"`, "2.62144e5"))})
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
	if out, err := New().Read(context.Background(), nil); out != nil || !errors.Is(err, errUnasked) {
		t.Fatal(out, err)
	}
}

func readFixture(t *testing.T) (envelope.Method, *readWorkspace, *accessrepo.Repository, wire.ComputerReadRequest) {
	t.Helper()
	contract, native, access, body := readContractFixture(t)
	return open(t)(only(contract), wire.Context{ProfileId: "test", BackendGeneration: "generation"}), native, access, body
}

func TestReadMapsExactCorrelationAndUint64(t *testing.T) {
	method, native, _, body := readFixture(t)
	body.Range = &wire.ComputerReadRange{Offset: "18446744073709551615", Length: 4}
	next := uint64(math.MaxUint64)
	native.result = store.ReadResponse{Text: "🌊", Bytes: math.MaxUint64, Page: &store.Page{Offset: math.MaxUint64, Size: math.MaxUint64, NextOffset: &next}}
	out := invokeRead(t, method, body)
	if out.Status != "ok" || wire.Validate("ComputerReadResponse", out.Data) != nil {
		t.Fatalf("wrong response %s", out.Data)
	}
	var result wire.ComputerReadResponse
	if err := json.Unmarshal(out.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.OwnerId != body.OwnerId || result.SessionId != body.SessionId || result.TaskId != body.TaskId || result.TaskEpoch != body.TaskEpoch || result.ParticipantId != body.ParticipantId || result.TurnId != body.TurnId || result.Generation != body.Generation || result.CallId != body.CallId || result.WorkspaceId != body.WorkspaceId || result.RelativePath != body.RelativePath {
		t.Fatal("correlation lost")
	}
	if result.Bytes != "18446744073709551615" || result.Page == nil || result.Page.Offset != body.Range.Offset || result.Page.Size != body.Range.Offset || result.Page.NextOffset == nil || *result.Page.NextOffset != body.Range.Offset || native.request.Range.Offset != math.MaxUint64 {
		t.Fatal("uint64 precision lost")
	}
}

func TestReadRefusalPreservesOwnerSourceAndRetry(t *testing.T) {
	for _, mode := range []string{"escape", "revoked", "owner"} {
		t.Run(mode, func(t *testing.T) {
			method, native, access, body := readFixture(t)
			code, source := "COMPUTER_PATH_INVALID", "task-grant"
			switch mode {
			case "escape":
				body.RelativePath = "../private"
			case "revoked":
				access.RevokeParticipant("participant")
				code, source = "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store"
			case "owner":
				body.OwnerId = "other"
				code, source = "AUTHORITY_OWNER_MISMATCH", "task-grant"
			}
			out := invokeRead(t, method, body)
			var refused wire.ComputerReadRefusal
			if err := json.Unmarshal(out.Data, &refused); err != nil {
				t.Fatal(err)
			}
			if out.Status != "refused" || refused.Code != code || refused.Source != source || refused.Retry != "never" || refused.Request == nil || *refused.Request != body || native.calls != 0 {
				t.Fatalf("wrong refusal %+v, calls %d", refused, native.calls)
			}
		})
	}
}

func TestReadNativeDiagnosticCrossesServiceContractAndWire(t *testing.T) {
	contract, native, _, body := readContractFixture(t)
	method := open(t)(only(contract), wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	native.err = &authority.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: "policy", Reason: "policy_denied"}
	out := invokeRead(t, method, body)
	var result wire.ComputerReadRefusal
	if err := json.Unmarshal(out.Data, &result); err != nil || wire.Validate("ComputerReadRefusal", out.Data) != nil {
		t.Fatalf("invalid refusal: %s %v", out.Data, err)
	}
	if out.Status != "refused" || result.Stage == nil || *result.Stage != "policy" || result.Reason == nil || *result.Reason != "policy_denied" || result.Retry != "never" || native.calls != 1 {
		t.Fatalf("diagnostic lost: %+v", result)
	}
	authorize := ReadAuthorization(only(contract))
	authorized := invokeRead(t, authorize, body)
	var proof wire.ComputerReadDiagnosticAuthorizationResponse
	if json.Unmarshal(authorized.Data, &proof) != nil || authorized.Status != "ok" || result.DiagnosticBinding == nil || len(proof.DiagnosticBinding) != 64 || *result.DiagnosticBinding != proof.DiagnosticBinding || native.calls != 1 {
		t.Fatal("authorization did not bind the original refusal without another read")
	}
}

func TestReadRejectsMalformedTypedBodiesBeforeOwner(t *testing.T) {
	method, native, _, body := readFixture(t)
	raw, _ := json.Marshal(body)
	for _, data := range [][]byte{[]byte(`{}`), bytes.Replace(raw, []byte(`"9007199254740993"`), []byte(`9007199254740993`), 1), bytes.Replace(raw, []byte(`"9007199254740993"`), []byte(`"18446744073709551616"`), 1), bytes.Replace(raw, []byte(`"ownerId":"owner"`), []byte(`"ownerId":"owner","root":"/private"`), 1), []byte(`{"ownerId":"owner","ownerId":"other"}`)} {
		out, err := method.Handle(context.Background(), envelope.Request{RequestID: "r", Body: data})
		if err != nil || out.Status != "refused" || out.Code != "invalid_read_request" || wire.Validate("ComputerReadRefusal", out.Data) != nil {
			t.Fatalf("wrong malformed refusal %v %+v", err, out)
		}
	}
	for _, length := range []uint32{0, 3, 262145} {
		body.Range = &wire.ComputerReadRange{Offset: "0", Length: length}
		if invokeRead(t, method, body).Code != "invalid_read_request" {
			t.Fatal("unbounded length accepted")
		}
	}
	if native.calls != 0 {
		t.Fatal("malformed body reached Computer")
	}
}

func TestEscapedReadOutputIsTypedRefusalBeforeFrameWrite(t *testing.T) {
	method, native, _, body := readFixture(t)
	native.result.Text = strings.Repeat("<", 262144)
	native.result.Bytes = 262144
	data, _ := json.Marshal(body)
	server, err := desktopserver.New(desktopserver.Config{BuildID: "build", ProfileID: "test", Generation: "generation", Methods: map[string]envelope.Method{"computer.workspace.read": method}})
	if err != nil {
		t.Fatal(err)
	}
	var input, output bytes.Buffer
	for _, req := range []wire.Request{
		{Jsonrpc: "2.0", Id: seq(1), Method: "core.handshake", Params: wire.Call{Body: json.RawMessage(`{"protocolMajor":2,"protocolMinor":0,"buildId":"build","profileId":"test"}`)}},
		{Jsonrpc: "2.0", Id: seq(2), Method: "computer.workspace.read", Params: wire.Call{Context: &wire.Context{ProfileId: "test", BackendGeneration: "generation"}, Body: data}},
		{Jsonrpc: "2.0", Id: seq(3), Method: "core.status", Params: wire.Call{Context: &wire.Context{ProfileId: "test", BackendGeneration: "generation"}, Body: json.RawMessage(`{}`)}},
	} {
		encoded, _ := json.Marshal(req)
		if err := ipc.WriteFrame(&input, encoded); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Serve(context.Background(), io.NopCloser(&input), readWriter{Writer: &output}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		raw, err := ipc.ReadFrame(&output)
		if err != nil {
			t.Fatal(err)
		}
		var response wire.Response
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			var refused wire.ComputerReadRefusal
			if err := json.Unmarshal(response.Result.Data, &refused); err != nil {
				t.Fatal(err)
			}
			if response.Result.Status != "refused" || refused.Code != "output_bound" || refused.Source != "transport" || refused.Retry != "never" || refused.Request == nil || strings.Contains(string(raw), `\u003c`) {
				t.Fatalf("wrong bounded response %s", raw)
			}
		} else if response.Result.Status != "ok" {
			t.Fatal("pipe was not preserved")
		}
	}
	if native.calls != 1 {
		t.Fatal("read retried")
	}
}

// Equivalent integer spellings must survive both schema bounds and the generated
// nested range decoder; uint64 decimal-string fields are never normalized.
func TestReadRangeIntegerSpellings(t *testing.T) {
	for _, number := range []string{"4", "4.0", "4e0", "40e-1", "262144", "2.62144e5", "4.0000000000000000001", "0.0000000000000000000000004e25"} {
		method, native, _, body := readFixture(t)
		encoded, _ := json.Marshal(body)
		raw := append(append([]byte{}, encoded[:len(encoded)-1]...), []byte(`,"range":{"offset":"9007199254740993","length":`+number+`}}`)...)
		if err := wire.Validate("ComputerReadRequest", raw); err != nil {
			t.Fatalf("%s: %v", number, err)
		}
		var decoded wire.ComputerReadRequest
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("typed %s: %v", number, err)
		}
		out, err := method.Handle(context.Background(), envelope.Request{RequestID: "r", Body: raw})
		if err != nil || out.Status != "ok" || native.request.Range.Offset != 9007199254740993 || native.request.Range.Length != decoded.Range.Length {
			t.Fatalf("%s: %v %+v", number, err, out)
		}
	}
	for _, number := range []string{"3.0", "262145e0", "4.5", "1e1000", "-4"} {
		raw := []byte(`{"offset":"0","length":` + number + `}`)
		var decoded wire.ComputerReadRange
		if wire.Validate("ComputerReadRange", raw) == nil || json.Unmarshal(raw, &decoded) == nil {
			t.Fatalf("admitted %s", number)
		}
	}
}

// Source-only adapter composition tests: fake workspace/clock/authority owners.
// These do not establish a production lease, native filesystem or provider path.
func TestOperationReadResolvesEachParsedRequestExactlyOnce(t *testing.T) {
	first, nativeFirst, _, body := readContractFixture(t)
	second, nativeSecond, _, _ := readContractFixture(t)
	body.Range = &wire.ComputerReadRange{Offset: "0", Length: 4}
	calls := 0
	method := open(t)(func(_ context.Context, operation workspacect.ReadRequest) (*workspacect.Contract, error) {
		calls++
		if operation.TaskEpoch != 9007199254740993 || operation.Generation != math.MaxUint64 || operation.CallID != body.CallId {
			t.Fatalf("lost parsed correlation: %+v", operation)
		}
		if operation.Range == nil || operation.Range.Offset != 0 || operation.Range.Length != 4 {
			t.Fatal("lost range")
		}
		// A resolver owns an independent DTO; mutation cannot rewrite the input
		// later dispatched to its selected contract or disclosed to the caller.
		operation.OwnerID = "other"
		operation.Range.Offset = 99
		if calls == 1 {
			return first, nil
		}
		return second, nil
	}, wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	for i := 1; i <= 2; i++ {
		data, _ := json.Marshal(body)
		out, err := method.Handle(context.Background(), envelope.Request{RequestID: strconv.Itoa(i), Body: data})
		if err != nil || out == nil || out.Status != "ok" {
			t.Fatalf("read %d: %+v %v", i, out, err)
		}
	}
	if calls != 2 || nativeFirst.calls != 1 || nativeSecond.calls != 1 || nativeFirst.request.Range.Offset != 0 || nativeSecond.request.Range.Offset != 0 {
		t.Fatalf("connection-cached contract or rewritten request: %d %d %d", calls, nativeFirst.calls, nativeSecond.calls)
	}
}

func TestOperationReadMalformedOrCancelledNeverResolves(t *testing.T) {
	_, _, _, body := readContractFixture(t)
	calls := 0
	method := open(t)(func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) {
		calls++
		return nil, nil
	}, wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	for _, raw := range []string{`{}`, `{"ownerId":"owner","root":"/private"}`, `{"ownerId":"owner","ownerId":"other"}`} {
		out, err := method.Handle(context.Background(), envelope.Request{RequestID: "r", Body: json.RawMessage(raw)})
		if err != nil || out == nil || out.Code != "invalid_read_request" {
			t.Fatalf("malformed: %+v %v", out, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data, _ := json.Marshal(body)
	out, err := method.Handle(ctx, envelope.Request{RequestID: "cancelled", Body: data})
	if err != nil || out == nil || out.Status != "refused" || out.Code != "WORKSPACE_REQUEST_CANCELLED" || calls != 0 {
		t.Fatalf("cancelled or malformed request reached resolver: %+v %v calls=%d", out, err, calls)
	}
}

func TestOperationReadUnavailableAndResolverRefusalDoNotDispatch(t *testing.T) {
	_, native, _, body := readContractFixture(t)
	peer := wire.Context{ProfileId: "test", BackendGeneration: "generation"}
	for _, mode := range []string{"missing", "unavailable", "refused", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			original := errors.New("admission outcome unknown")
			var resolve workspacect.Factory[workspacect.ReadRequest]
			if mode != "missing" {
				resolve = func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) {
					calls++
					if mode == "refused" {
						return nil, &workspacect.Failure{Code: "AUTHORITY_TASK_MISMATCH", Source: "task-grant", Retry: "never"}
					}
					if mode == "unknown" {
						return nil, original
					}
					return nil, nil
				}
			}
			data, _ := json.Marshal(body)
			out, err := open(t)(resolve, peer).Handle(context.Background(), envelope.Request{RequestID: "r", Body: data})
			if mode == "unknown" {
				if out != nil || !errors.Is(err, original) {
					t.Fatalf("unknown replaced: %+v %v", out, err)
				}
			} else if mode == "refused" {
				var refused wire.ComputerReadRefusal
				if err != nil || out == nil || json.Unmarshal(out.Data, &refused) != nil || refused.Request == nil || *refused.Request != body || refused.Code != "AUTHORITY_TASK_MISMATCH" || refused.Retry != "never" || out.Status != "refused" {
					t.Fatalf("refusal rewritten: %+v %v", out, err)
				}
			} else if err != nil || out == nil || out.Status != "unavailable" || out.Code != "capability_unavailable" {
				t.Fatalf("unavailable: %+v %v", out, err)
			}
			want := 1
			if mode == "missing" {
				want = 0
			}
			if calls != want || native.calls != 0 {
				t.Fatalf("resolver retried/dispatched: %d %d", calls, native.calls)
			}
		})
	}
}

func TestOperationReadSelectedOwnerRefusalNeverReissuesContract(t *testing.T) {
	contract, native, access, body := readContractFixture(t)
	access.RevokeParticipant("participant")
	calls := 0
	method := open(t)(func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) {
		calls++
		return contract, nil
	}, wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	out := invokeRead(t, method, body)
	if out.Status != "refused" || out.Code != "COMPUTER_PARTICIPANT_NOT_FOUND" || calls != 1 || native.calls != 0 {
		t.Fatalf("refusal reminted lease or dispatched: %+v %d %d", out, calls, native.calls)
	}
}
