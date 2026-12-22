package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/modules/computer/app/services/workspace"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/pkg/ipc"
)

type readWorkspace struct {
	result  store.ReadResponse
	err     error
	calls   int
	request store.ReadRequest
}

func (w *readWorkspace) Read(_ context.Context, r store.ReadRequest) (*store.ReadResponse, error) {
	w.calls++
	w.request = r
	if w.err != nil {
		return nil, w.err
	}
	return &w.result, nil
}
func (w *readWorkspace) AuthorizeReadDiagnostic(context.Context, store.ReadRequest) error { return nil }
func (w *readWorkspace) BindReadDiagnostic(_ store.ReadRequest, value store.ReadDiagnosticSnapshot) (string, error) {
	raw, err := json.Marshal(value)
	return fmt.Sprintf("%x", sha256.Sum256(raw)), err
}

// The service finds the policy at run time; a fixture that stops implementing it
// must stop compiling.
var _ store.ReadDiagnosticPolicy = (*readWorkspace)(nil)

func (w *readWorkspace) List(context.Context, store.ListRequest) (*store.ListResponse, error) {
	panic("not used")
}

func readFixture(t *testing.T) (Method, *readWorkspace, *accessrepo.Repository, wire.ComputerReadRequest) {
	t.Helper()
	contract, native, access, body := readContractFixture(t)
	return ReadMethod(contract, wire.Context{ProfileId: "test", BackendGeneration: "generation"}), native, access, body
}

func readContractFixture(t *testing.T) (*workspacect.Contract, *readWorkspace, *accessrepo.Repository, wire.ComputerReadRequest) {
	t.Helper()
	now := time.Date(2026, 10, 2, 20, 0, 0, 0, time.UTC)
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 17, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "workspace", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: now.Add(time.Hour)}
	grant, err := authority.Derive(approval, authority.Admission{AuthorityID: "authority", Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993}, ComputerID: "computer", ComputerGeneration: 17, Policy: authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "workspace", Root: "/disposable", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: now.Add(time.Hour)}}, now)
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{ParticipantID: "participant", Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil {
		t.Fatal(err)
	}
	access := accessrepo.New()
	access.PutApproval(approval)
	access.PutParticipant(*participant)
	native := &readWorkspace{result: store.ReadResponse{Text: "🌊", Bytes: 4, SHA256: strings.Repeat("a", 64)}}
	contract := workspacect.New(workspacesvc.New(access, native, fake.Clock{At: now}))
	body := wire.ComputerReadRequest{OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "9007199254740993", ParticipantId: "participant", TurnId: "turn", Generation: "18446744073709551615", CallId: "call", WorkspaceId: "workspace", RelativePath: "note.md"}
	return contract, native, access, body
}
func invokeRead(t *testing.T, method Method, body any) *Outcome {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), Request{RequestID: "r", Body: data})
	if err != nil {
		t.Fatal(err)
	}
	return out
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

func TestReadClassifiedRefusalCarriesOnlySafePair(t *testing.T) {
	for _, tc := range []struct {
		stage, reason string
		want          bool
	}{
		{"policy", "policy_denied", true},
		{"target", "link_not_supported", true},
		{"policy", "unsafe_root", false},
		{"target", "/private/path", false},
	} {
		out := readClassifiedRefusal(nil, &workspacect.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: tc.stage, Reason: tc.reason})
		var result wire.ComputerReadRefusal
		if err := json.Unmarshal(out.Data, &result); err != nil || wire.Validate("ComputerReadRefusal", out.Data) != nil {
			t.Fatalf("invalid refusal: %s %v", out.Data, err)
		}
		if (result.Stage != nil) != tc.want || (result.Reason != nil) != tc.want || result.Retry != "never" {
			t.Fatalf("wrong diagnostic: %+v", result)
		}
		if tc.want && (*result.Stage != tc.stage || *result.Reason != tc.reason) {
			t.Fatalf("wrong values: %+v", result)
		}
	}
}

func TestReadNativeDiagnosticCrossesServiceContractAndWire(t *testing.T) {
	contract, native, _, body := readContractFixture(t)
	method := ReadMethod(contract, wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	native.err = &authority.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: "policy", Reason: "policy_denied"}
	out := invokeRead(t, method, body)
	var result wire.ComputerReadRefusal
	if err := json.Unmarshal(out.Data, &result); err != nil || wire.Validate("ComputerReadRefusal", out.Data) != nil {
		t.Fatalf("invalid refusal: %s %v", out.Data, err)
	}
	if out.Status != "refused" || result.Stage == nil || *result.Stage != "policy" || result.Reason == nil || *result.Reason != "policy_denied" || result.Retry != "never" || native.calls != 1 {
		t.Fatalf("diagnostic lost: %+v", result)
	}
	authorize := ReadDiagnosticAuthorizationMethod(func(context.Context, ReadOperation) (*workspacect.Contract, error) { return contract, nil })
	authorized := invokeRead(t, authorize, body)
	var proof wire.ComputerReadDiagnosticAuthorizationResponse
	if json.Unmarshal(authorized.Data, &proof) != nil || authorized.Status != "ok" || result.DiagnosticBinding == nil || len(proof.DiagnosticBinding) != 64 || *result.DiagnosticBinding != proof.DiagnosticBinding || native.calls != 1 {
		t.Fatal("authorization did not bind the original refusal without another read")
	}
}

func TestDiagnosticAuthorizationUsesCurrentGrantWithoutNativeRead(t *testing.T) {
	contract, native, access, body := readContractFixture(t)
	method := ReadDiagnosticAuthorizationMethod(func(context.Context, ReadOperation) (*workspacect.Contract, error) { return contract, nil })
	if out := invokeRead(t, method, body); out.Status != "ok" || native.calls != 0 {
		t.Fatalf("authorization did not remain policy-only: %+v", out)
	}
	access.RevokeParticipant("participant")
	if out := invokeRead(t, method, body); out.Status != "refused" || native.calls != 0 {
		t.Fatalf("revoked authority disclosed: %+v", out)
	}
}
func TestReadRejectsMalformedTypedBodiesBeforeOwner(t *testing.T) {
	method, native, _, body := readFixture(t)
	raw, _ := json.Marshal(body)
	for _, data := range [][]byte{[]byte(`{}`), bytes.Replace(raw, []byte(`"9007199254740993"`), []byte(`9007199254740993`), 1), bytes.Replace(raw, []byte(`"9007199254740993"`), []byte(`"18446744073709551616"`), 1), bytes.Replace(raw, []byte(`"ownerId":"owner"`), []byte(`"ownerId":"owner","root":"/private"`), 1), []byte(`{"ownerId":"owner","ownerId":"other"}`)} {
		out, err := method.Handle(context.Background(), Request{RequestID: "r", Body: data})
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
	server, err := New(Config{BuildID: "build", ProfileID: "test", Generation: "generation", Methods: map[string]Method{"computer.workspace.read": method}})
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

type readWriter struct{ io.Writer }

func (readWriter) Close() error { return nil }

// Equivalent integer spellings must survive both schema bounds and the generated
// nested range decoder; uint64 decimal-string fields are never normalized.
func TestReadRangeIntegerSpellings(t *testing.T) {
	for _, number := range []string{"4", "4.0", "4e0", "40e-1", "262144", "2.62144e5"} {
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
		out, err := method.Handle(context.Background(), Request{RequestID: "r", Body: raw})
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
	method := ReadMethodForOperation(func(_ context.Context, operation ReadOperation) (*workspacect.Contract, error) {
		calls++
		if operation.RequestID != strconv.Itoa(calls) || operation.Input.TaskEpoch != 9007199254740993 || operation.Input.Generation != math.MaxUint64 || operation.Input.CallID != body.CallId {
			t.Fatalf("lost parsed correlation: %+v", operation)
		}
		if operation.Input.Range == nil || operation.Input.Range.Offset != 0 || operation.Input.Range.Length != 4 {
			t.Fatal("lost range")
		}
		// A resolver owns an independent DTO; mutation cannot rewrite the input
		// later dispatched to its selected contract or disclosed to the caller.
		operation.Input.OwnerID = "other"
		operation.Input.Range.Offset = 99
		if calls == 1 {
			return first, nil
		}
		return second, nil
	}, wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	for i := 1; i <= 2; i++ {
		data, _ := json.Marshal(body)
		out, err := method.Handle(context.Background(), Request{RequestID: strconv.Itoa(i), Body: data})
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
	method := ReadMethodForOperation(func(context.Context, ReadOperation) (*workspacect.Contract, error) {
		calls++
		return nil, nil
	}, wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	for _, raw := range []string{`{}`, `{"ownerId":"owner","root":"/private"}`, `{"ownerId":"owner","ownerId":"other"}`} {
		out, err := method.Handle(context.Background(), Request{RequestID: "r", Body: json.RawMessage(raw)})
		if err != nil || out == nil || out.Code != "invalid_read_request" {
			t.Fatalf("malformed: %+v %v", out, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data, _ := json.Marshal(body)
	out, err := method.Handle(ctx, Request{RequestID: "cancelled", Body: data})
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
			var resolve ReadFactory
			if mode != "missing" {
				resolve = func(context.Context, ReadOperation) (*workspacect.Contract, error) {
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
			out, err := ReadMethodForOperation(resolve, peer).Handle(context.Background(), Request{RequestID: "r", Body: data})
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
	method := ReadMethodForOperation(func(context.Context, ReadOperation) (*workspacect.Contract, error) {
		calls++
		return contract, nil
	}, wire.Context{ProfileId: "test", BackendGeneration: "generation"})
	out := invokeRead(t, method, body)
	if out.Status != "refused" || out.Code != "COMPUTER_PARTICIPANT_NOT_FOUND" || calls != 1 || native.calls != 0 {
		t.Fatalf("refusal reminted lease or dispatched: %+v %d %d", out, calls, native.calls)
	}
}
