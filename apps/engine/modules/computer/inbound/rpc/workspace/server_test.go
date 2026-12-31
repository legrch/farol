package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// opened binds every method of the service on a registry of its own, as boot does.
func opened(t *testing.T, interceptors ...connect.ServerInterceptor) map[string]rpc.Method {
	t.Helper()
	server := connect.NewServer(interceptors...)
	New().Register(server)
	var procedures []string
	for spec := range server.Specs() {
		procedures = append(procedures, spec.Procedure)
	}
	methods, err := rpc.Bind(server, OuterName, procedures...)
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

func workspaceMethods() protoreflect.MethodDescriptors {
	return computerv1.File_computer_v1_workspace_proto.Services().ByName("WorkspaceService").Methods()
}

// typed is what boot gives a connector of the opened methods.
func typed(opened map[string]rpc.Method) Typed {
	return Typed{Read: Read(opened), List: List(opened), Search: Search(opened), Catalogue: Catalogue(opened), Bootstrap: Bootstrap(opened)}
}

// A registered method that is not listed is opened nowhere: it has no desktop
// method, so neither the pipe nor a connector offers it as a capability, and a
// tool of the MCP process stands on such a capability.
func TestARegisteredMethodIsPublishedOnlyByTheList(t *testing.T) {
	server := connect.NewServer()
	New().Register(server)
	if registered := len(slices.Collect(server.Specs())); registered != workspaceMethods().Len() {
		t.Fatalf("%d methods registered", registered)
	}
	unopened, err := rpc.Bind(server, OuterName)
	if err != nil || len(unopened) != 0 {
		t.Fatal("an unlisted method was opened", unopened, err)
	}
	offered := func(opened map[string]rpc.Method) map[string][]string {
		return map[string][]string{
			"socket": slices.Collect(maps.Keys((Route{}).Methods(testPeer, typed(opened)))),
			"pipe":   slices.Collect(maps.Keys(Selected(testPeer, typed(opened), nil))),
		}
	}
	for where, names := range offered(unopened) {
		if len(names) != 0 {
			t.Errorf("the %s offers %q", where, names)
		}
	}
	for i := range workspaceMethods().Len() {
		method := workspaceMethods().Get(i)
		one, err := rpc.Bind(server, OuterName, "/"+string(method.Parent().FullName())+"/"+string(method.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for where, names := range offered(one) {
			if !slices.Contains(names, OuterName(method)) || len(names) != 1 {
				t.Errorf("the %s offers %q for %s alone", where, names, method.Name())
			}
		}
	}
}

// Two methods that the contract gives one name cannot both be opened, and a
// listed procedure that nobody registered fails the start.
func TestTheListRefusesOneNameForTwoMethodsAndAnAbsentMethod(t *testing.T) {
	const twin = "/farol.computer.v1.WorkspaceService/Twin"
	server := connect.NewServer()
	New().Register(server)
	server.Register(connect.Method{Spec: connect.Spec{Procedure: twin, StreamType: connect.StreamTypeUnary, Schema: workspaceMethods().ByName("Read")}})
	if opened, err := rpc.Bind(server, OuterName, computerv1connect.WorkspaceServiceReadProcedure, twin); opened != nil || err == nil || !strings.Contains(err.Error(), "computer.workspace.read") {
		t.Error("one name for two methods", opened, err)
	}
	if opened, err := rpc.Bind(server, OuterName, "/farol.computer.v1.WorkspaceService/Absent"); opened != nil || err == nil {
		t.Error("an absent method", opened, err)
	}
}

// The contract names a method and its fields as the wire schema does, with the
// same choice of strings and numbers.
func TestTheContractHasTheNamesOfTheWire(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../api/desktop/v1/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Methods     map[string]string `json:"methods"`
		Definitions map[string]struct {
			Fields map[string]struct {
				Type     string   `json:"type"`
				Optional bool     `json:"optional"`
				Values   []string `json:"values"`
			} `json:"fields"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for i := range workspaceMethods().Len() {
		if name := OuterName(workspaceMethods().Get(i)); schema.Methods[name] == "" {
			t.Errorf("the wire has no method %q", name)
		}
	}
	kinds := map[string]protoreflect.Kind{"id": protoreflect.StringKind, "string": protoreflect.StringKind, "text": protoreflect.StringKind, "decimal": protoreflect.Uint64Kind, "uint32": protoreflect.Uint32Kind,
		"boolean": protoreflect.BoolKind}
	// The wire says json for what it has no type for. The contract has the type.
	free := map[string]struct {
		of   string
		list bool
	}{
		"ListResponse.entries":           {"string", true},
		"SearchResponse.matches":         {"ComputerSearchMatch", true},
		"CatalogueResponse.workspaces":   {"ComputerCatalogueEntry", true},
		"BootstrapResponse.complete":     {"boolean", false},
		"BootstrapResponse.instructions": {"ComputerInstruction", true},
	}
	messages := computerv1.File_computer_v1_workspace_proto.Messages()
	outcomes := map[protoreflect.Name]string{}
	variants := messages.ByName("Instruction").Fields()
	for i := range variants.Len() {
		outcomes[variants.Get(i).Message().Name()] = string(variants.Get(i).Name())
	}
	if len(outcomes) != 3 {
		t.Errorf("the outcomes of an instruction: %q", outcomes)
	}
	for i := range messages.Len() {
		message := messages.Get(i)
		if message.Name() == "Instruction" {
			continue // the wire has its variants alone
		}
		shape := schema.Definitions["Computer"+string(message.Name())].Fields
		// The outcome of an instruction is its status on the wire.
		if outcome := outcomes[message.Name()]; outcome != "" {
			if !slices.Equal(shape["status"].Values, []string{outcome}) {
				t.Errorf("%s is the outcome %s, the wire says %q", message.Name(), outcome, shape["status"].Values)
			}
			delete(shape, "status")
		}
		if len(shape) != message.Fields().Len() {
			t.Errorf("%s has %d fields, the wire %d", message.Name(), message.Fields().Len(), len(shape))
		}
		for j := range message.Fields().Len() {
			field := message.Fields().Get(j)
			wanted, ok := shape[field.JSONName()]
			list := false
			if wanted.Type == "json" {
				form := free[string(message.Name())+"."+field.JSONName()]
				wanted.Type, list = form.of, form.list
			}
			kind, scalar := kinds[wanted.Type]
			if !scalar {
				kind = protoreflect.MessageKind
			}
			if !ok || field.Kind() != kind || field.IsList() != list || scalar && field.HasPresence() != wanted.Optional {
				t.Errorf("%s.%s is not the field of the wire: %+v", message.Name(), field.JSONName(), wanted)
			}
			if !scalar && (field.Message() == nil || "Computer"+string(field.Message().Name()) != wanted.Type) {
				t.Errorf("%s.%s is no %s", message.Name(), field.JSONName(), wanted.Type)
			}
		}
	}
}

// The read over the module's own service, with a workspace and an authority
// that are doubles.
type readWorkspace struct {
	files.Unasked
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
var _ store.Workspace = (*readWorkspace)(nil)

func (w *readWorkspace) List(context.Context, store.ListRequest) (*store.ListResponse, error) {
	panic("not used")
}

func readContractFixture(t *testing.T, lease ...func(*authority.Binding)) (*workspacect.Contract, *readWorkspace, *accessrepo.Repository, wire.ComputerReadRequest) {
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
	binding := authority.Binding{Identity: grant.Identity, ParticipantID: "participant", TurnID: "turn"}
	for _, change := range lease {
		change(&binding)
	}
	contract := contracted(t, discoveryAccess{Repository: access, binding: binding}, native, now)
	body := wire.ComputerReadRequest{OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "9007199254740993", ParticipantId: "participant", TurnId: "turn", Generation: "18446744073709551615", CallId: "call", WorkspaceId: "workspace", RelativePath: "note.md"}
	return contract, native, access, body
}

// contracted is the contract over the module's own service under one lease.
func contracted(t *testing.T, lease capability.ExecutionAccessRepository, native store.Workspace, now time.Time) *workspacect.Contract {
	t.Helper()
	service, err := workspacesvc.For(workspacesvc.New(workspacesvc.Dependencies{Workspace: native, Clock: fake.Clock{At: now}}), lease)
	if err != nil {
		t.Fatal(err)
	}
	return workspacect.New(service)
}

func invokeRead(t *testing.T, method envelope.Method, body any) *envelope.Outcome {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), envelope.Request{RequestID: "r", Body: data})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type readWriter struct{ io.Writer }

func (readWriter) Close() error { return nil }

// only is the factory of a caller that has one contract.
func only(contract *workspacect.Contract) workspacect.Factory[workspacect.ReadRequest] {
	return func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) { return contract, nil }
}

// seq names the n-th ordinary request on a test connection.
func seq(n uint64) string {
	return "desktop-call:00000000-0000-4000-8000-000000000001:" + strconv.FormatUint(n, 10)
}
