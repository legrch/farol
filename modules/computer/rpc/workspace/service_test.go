package workspace

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func workspaceMethods() protoreflect.MethodDescriptors {
	return computerv1.File_computer_v1_workspace_proto.Services().ByName("WorkspaceService").Methods()
}

// A registered method that is not listed is opened nowhere: it has no desktop
// method, so neither the pipe nor a connector offers it as a capability, and a
// tool of the MCP process stands on such a capability.
func TestARegisteredMethodIsPublishedOnlyByTheList(t *testing.T) {
	server := connect.NewServer()
	Register(server)
	if registered := len(slices.Collect(server.Specs())); registered != workspaceMethods().Len() {
		t.Fatalf("%d methods registered", registered)
	}
	opened, err := rpc.Bind(server, OuterName)
	if err != nil || len(opened) != 0 || Read(opened) != nil {
		t.Fatal("an unlisted method was opened", opened, err)
	}
	none := connector.Typed{Read: Read(opened)}
	for where, methods := range map[string][]string{
		"socket": slices.Collect(maps.Keys((&connector.Route{}).Methods(testPeer, none))),
		"pipe":   slices.Collect(maps.Keys(connector.Selected(testPeer, none, nil))),
	} {
		if slices.Contains(methods, "computer.workspace.read") || len(methods) != 4 {
			t.Errorf("the %s offers %q", where, methods)
		}
	}
	listed := connector.Typed{Read: open(t)}
	if offered := connector.Selected(testPeer, listed, nil); offered["computer.workspace.read"].Handle == nil || len(offered) != 5 {
		t.Error("the listed read is not offered")
	}
}

// Two methods that the contract gives one name cannot both be opened, and a
// listed procedure that nobody registered fails the start.
func TestTheListRefusesOneNameForTwoMethodsAndAnAbsentMethod(t *testing.T) {
	const twin = "/farol.computer.v1.WorkspaceService/Twin"
	server := connect.NewServer()
	Register(server)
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
	raw, err := os.ReadFile("../../../../api/desktop/v1/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Methods     map[string]string `json:"methods"`
		Definitions map[string]struct {
			Fields map[string]struct {
				Type     string `json:"type"`
				Optional bool   `json:"optional"`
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
	kinds := map[string]protoreflect.Kind{"id": protoreflect.StringKind, "string": protoreflect.StringKind, "decimal": protoreflect.Uint64Kind, "uint32": protoreflect.Uint32Kind}
	messages := computerv1.File_computer_v1_workspace_proto.Messages()
	for i := range messages.Len() {
		message := messages.Get(i)
		shape := schema.Definitions["Computer"+string(message.Name())].Fields
		if len(shape) != message.Fields().Len() {
			t.Errorf("%s has %d fields, the wire %d", message.Name(), message.Fields().Len(), len(shape))
		}
		for j := range message.Fields().Len() {
			field := message.Fields().Get(j)
			wanted, ok := shape[field.JSONName()]
			kind, scalar := kinds[wanted.Type]
			if !scalar {
				kind = protoreflect.MessageKind
			}
			if !ok || field.Kind() != kind || field.HasPresence() != wanted.Optional {
				t.Errorf("%s.%s is not the field of the wire: %+v", message.Name(), field.JSONName(), wanted)
			}
			if !scalar && "Computer"+string(field.Message().Name()) != wanted.Type {
				t.Errorf("%s.%s is a %s", message.Name(), field.JSONName(), field.Message().Name())
			}
		}
	}
}
