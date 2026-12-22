package intent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// ownerDouble records the command it was given and answers with err or a fixed
// result.
type ownerDouble struct {
	err      error
	admit    intentsvc.AdmitCommand
	approve  intentsvc.ApproveCommand
	revoke   intentsvc.RevokeCommand
	resolve  intentsvc.ResolveCommand
	promote  intentsvc.PromoteCommand
	withdraw intentsvc.WithdrawCommand
}

func (o *ownerDouble) Admit(_ context.Context, c intentsvc.AdmitCommand) (*intentsvc.AdmitResult, error) {
	o.admit = c
	return &intentsvc.AdmitResult{Receipt: held}, o.err
}
func (o *ownerDouble) Approve(_ context.Context, c intentsvc.ApproveCommand) (*intentsvc.ApproveResult, error) {
	o.approve = c
	return &intentsvc.ApproveResult{Approved: intentsvc.Approved{ApprovalID: "approval", PrincipalKey: c.Approval.ConfirmedPrincipalKey}}, o.err
}
func (o *ownerDouble) Revoke(_ context.Context, c intentsvc.RevokeCommand) (*intentsvc.RevokeResult, error) {
	o.revoke = c
	return &intentsvc.RevokeResult{}, o.err
}
func (o *ownerDouble) Resolve(_ context.Context, c intentsvc.ResolveCommand) (*intentsvc.ResolveResult, error) {
	o.resolve = c
	return &intentsvc.ResolveResult{Capture: capture}, o.err
}
func (o *ownerDouble) Promote(_ context.Context, c intentsvc.PromoteCommand) (*intentsvc.PromoteResult, error) {
	o.promote = c
	return &intentsvc.PromoteResult{Handle: peer.IntentHandle{ID: "handle", Binding: peer.IntentBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "admit", TurnGeneration: 2}}}, o.err
}
func (o *ownerDouble) Withdraw(_ context.Context, c intentsvc.WithdrawCommand) (*intentsvc.WithdrawResult, error) {
	o.withdraw = c
	return &intentsvc.WithdrawResult{}, o.err
}

var held = peer.IntentReceipt{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1", OperationID: "admit", StoreRevision: "5"}

var response = wire.ChatComputerAdmissionResponse{OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "1", ParticipantId: "participant", TurnId: "turn", Generation: "1", AdmissionOperationId: "admit", StoreRevision: "5"}

var selected = peer.IntentSelection{Provider: "farol", Alias: "chatgpt", AccountID: strings.Repeat("c", 64), ModelID: "model", Effort: "low", Mode: "standard", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}

var capture = peer.IntentCapture{Selection: selected,
	Resolution: peer.IntentResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: selected, ConfigSHA256: strings.Repeat("5", 64), TranslationID: "configured"},
	Required:   peer.IntentControls{Model: true, Effort: true, Mode: true, Connector: true}}

var published = wire.ComputerAuthorityPublication{Fence: "7", StoreRevision: "4", SettingsRevision: "1", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}

var admission = wire.ChatComputerAdmissionRequest{Publication: published, SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{"work"}}

var observation = wire.BrowserAccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: "1", ExpiresAtMillis: "100"}

func approval() wire.ChatReadIntentAccountApprove {
	return wire.ChatReadIntentAccountApprove{Admission: response, Observation: observation, ConfirmedPrincipalKey: observation.PrincipalKey}
}

func promotion() wire.ChatReadIntentPromote {
	v := resolved(response, capture)
	return wire.ChatReadIntentPromote{Admission: response, Selection: v.Selection, Resolution: v.Resolution, Required: v.Required, Prompt: "prompt"}
}

func resolution() wire.ChatReadIntentResolve {
	low := "low"
	return wire.ChatReadIntentResolve{Admission: response, Requested: wire.ChatModelRequest{Effort: &low},
		Policy:   wire.ChatModelPolicy{DefaultHarness: "browser", Harnesses: []wire.ChatHarnessPolicy{{Name: "browser", DefaultModel: "chatgpt", Models: []wire.ChatConfiguredModel{{Alias: "chatgpt", Model: "model"}}}}},
		Profiles: []wire.ChatBrowserModelProfile{{Id: "configured", Executor: "browser", RuntimeModel: "model", ModelId: "model", DefaultEffort: "low", Mode: "standard", Efforts: []wire.ChatModelEffort{{Requested: "low", Resolved: "low"}}}}}
}

type fixture struct {
	owner       *ownerDouble
	adapter     *Adapter
	publication wire.ComputerAuthorityPublication
	catalogued  wire.ChatModelPolicy
}

func newFixture() *fixture {
	f := &fixture{owner: &ownerDouble{}}
	f.adapter = New(f.owner, func(p wire.ComputerAuthorityPublication) connector.Publication {
		f.publication = p
		return connector.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision}
	}, func(p wire.ChatModelPolicy, _ []wire.ChatBrowserModelProfile) (peer.IntentCatalogue, error) {
		f.catalogued = p
		return nil, nil
	})
	return f
}

func (f *fixture) call(t *testing.T, method, operation string, value any) (*desktop.Outcome, error) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return f.adapter.Methods()[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: body})
}

func methodBodies() map[string]any {
	return map[string]any{
		"chat.turn":                       admission,
		"chat.readintent.account.approve": approval(),
		"chat.readintent.account.revoke":  wire.ChatReadIntentAccountRevoke{Admission: response, ApprovalId: "approval"},
		"chat.readintent.resolve":         resolution(),
		"chat.readintent.promote":         promotion(),
		"chat.readintent.withdraw":        wire.ChatReadIntentWithdraw{Admission: response},
	}
}

func TestMethodsAreTheSixReadIntentOperations(t *testing.T) {
	got := make([]string, 0, 6)
	// Every method leaves the reader: the pipe carries the browser replies too.
	for name, method := range newFixture().adapter.Methods() {
		if method.Handle == nil || !method.Concurrent || method.AfterReply != nil {
			t.Fatal("method shape", name)
		}
		got = append(got, name)
	}
	slices.Sort(got)
	want := []string{"chat.readintent.account.approve", "chat.readintent.account.revoke", "chat.readintent.promote", "chat.readintent.resolve", "chat.readintent.withdraw", "chat.turn"}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestMethodsRefuseAMissingOperationOrAForeignBody(t *testing.T) {
	for method, body := range methodBodies() {
		for _, c := range []struct {
			operation string
			body      any
		}{{"", body}, {"operation", map[string]any{"extra": true}}} {
			out, err := newFixture().call(t, method, c.operation, c.body)
			if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(method, out, err)
			}
		}
	}
}

// Without an owner every method is unavailable and reaches nothing.
func TestMethodsWithoutAnOwner(t *testing.T) {
	f := newFixture()
	f.adapter = ForOwner(nil, f.adapter.publication, f.adapter.catalogue)
	for method, body := range methodBodies() {
		out, err := f.call(t, method, "operation", body)
		if out != nil || err == nil {
			t.Fatal(method, out, err)
		}
		want := "read_intent_unavailable"
		if method == "chat.turn" {
			want = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		}
		if !strings.Contains(err.Error(), want) {
			t.Fatal(method, err)
		}
	}
	if ForOwner(&intentsvc.Service{}, nil, nil).owner == nil {
		t.Fatal("owner dropped")
	}
}

// blockedOwner stands for an owner whose effects gate a waiting promotion holds.
type blockedOwner struct {
	*ownerDouble
	held <-chan struct{}
}

func (o blockedOwner) Admit(ctx context.Context, c intentsvc.AdmitCommand) (*intentsvc.AdmitResult, error) {
	<-o.held
	return o.ownerDouble.Admit(ctx, c)
}
func (o blockedOwner) Withdraw(ctx context.Context, c intentsvc.WithdrawCommand) (*intentsvc.WithdrawResult, error) {
	<-o.held
	return o.ownerDouble.Withdraw(ctx, c)
}
func (o blockedOwner) Approve(ctx context.Context, c intentsvc.ApproveCommand) (*intentsvc.ApproveResult, error) {
	<-o.held
	return o.ownerDouble.Approve(ctx, c)
}
func (o blockedOwner) Revoke(ctx context.Context, c intentsvc.RevokeCommand) (*intentsvc.RevokeResult, error) {
	<-o.held
	return o.ownerDouble.Revoke(ctx, c)
}
func (o blockedOwner) Resolve(ctx context.Context, c intentsvc.ResolveCommand) (*intentsvc.ResolveResult, error) {
	<-o.held
	return o.ownerDouble.Resolve(ctx, c)
}

// The pipe carries the browser replies too, so a call that waits for the
// effects gate or writes Chat's journal must not stop the frame that follows it.
func TestMethodsHeldByTheirOwnerLeaveTheReaderFree(t *testing.T) {
	for _, method := range []string{"chat.turn", "chat.readintent.account.approve", "chat.readintent.account.revoke", "chat.readintent.resolve", "chat.readintent.withdraw"} {
		t.Run(method, func(t *testing.T) {
			held := make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(held) }) }
			f := newFixture()
			f.adapter.owner = blockedOwner{f.owner, held}
			server, err := desktop.New(desktop.Config{BuildID: "build", ProfileID: "profile", Generation: "backend", Methods: f.adapter.Methods()})
			if err != nil {
				t.Fatal(err)
			}
			in, requests := io.Pipe()
			responses, out := io.Pipe()
			ctx, cancel := context.WithCancel(context.Background())
			served := make(chan struct{})
			go func() { defer close(served); _ = server.Serve(ctx, in, out) }()
			t.Cleanup(func() { release(); cancel(); <-served })
			answered := make(chan string, 3)
			go func() {
				for {
					data, err := ipc.ReadFrame(responses)
					var response wire.Response
					if err != nil || json.Unmarshal(data, &response) != nil || response.Id == nil {
						return
					}
					answered <- *response.Id
				}
			}()
			sent := 0
			send := func(name, operation string, value any) string {
				sent++
				id := fmt.Sprintf("desktop-call:a0000000-0000-4000-8000-000000000001:%d", sent)
				call := wire.Call{Body: json.RawMessage(`{}`)}
				if value != nil {
					call.Body, _ = json.Marshal(value)
				}
				if name != "core.handshake" {
					call.Context = &wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
				}
				if operation != "" {
					call.OperationId = &operation
				}
				raw, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: name, Params: call})
				if err == nil {
					// A lost frame shows as a missing answer in await.
					_ = ipc.WriteFrame(requests, raw)
				}
				return id
			}
			await := func(id string) {
				t.Helper()
				select {
				case got := <-answered:
					if got != id {
						t.Fatal("answered", got, "want", id)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the reader is blocked: no answer to", id)
				}
			}
			await(send("core.handshake", "", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: "build", ProfileId: "profile"}))
			waiting := send(method, "operation", methodBodies()[method])
			// A pipe write returns only when the reader takes the frame.
			status := make(chan string, 1)
			go func() { status <- send("core.status", "", nil) }()
			select {
			case id := <-status:
				await(id)
			case <-time.After(5 * time.Second):
				t.Fatal("the reader is blocked")
			}
			release()
			await(waiting)
		})
	}
}
