package boot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

// Actual registered wire handlers and Go owners; the endpoint, filesystem and
// journal are injected. This is not native/socket/normal-app acceptance.
func connectorMutationInvoke(t *testing.T, s *computerConnector, method, operation string, in any) *desktop.Outcome {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.slotNow().Transport().(*connectorEndpointFixture).methods[method]
	if handler.Handle == nil {
		t.Fatal("missing registered mutation route", method)
	}
	out, err := handler.Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: operation, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func connectorWireWrite(s *computerConnector) wire.ComputerConnectorWrite {
	return wire.ComputerConnectorWrite{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "write-call", WorkspaceId: "work", RelativePath: "note.md", Content: "new"}
}

func connectorWireResult(t *testing.T, out *desktop.Outcome) wire.ComputerConnectorMutationResponse {
	t.Helper()
	var result wire.ComputerConnectorMutationResponse
	if out == nil || out.Status != "ok" || wire.Validate("ComputerConnectorMutationResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil {
		t.Fatal("invalid mutation reply", out)
	}
	return result
}

func TestConnectorMutationWireRoundTripAndReadAfterReconnect(t *testing.T) {
	s, _, journal, native, launch := connectorMutationFixture(t)
	in := connectorWireWrite(s)
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.write", "write-operation", in))
	if first.Origin.Binding != connectordesktop.BindingToWire(s.slotNow().Opened().Endpoint.Binding) || first.Origin.Execution != in.Execution || first.Origin.CallId != in.CallId || first.Receipt == nil || first.Receipt.Operation != "write" || first.Origin.Binding.ConnectorGeneration != "9007199254740993" {
		t.Fatal("crossed original write")
	}
	edit := wire.ComputerConnectorEdit{Execution: in.Execution, CallId: "edit-call", WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath, ExpectedSHA256: first.Receipt.AfterSHA256, Edits: []wire.ComputerTextEdit{{OldText: "new", NewText: "edited"}}}
	second := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.edit", "edit-operation", edit))
	if second.Receipt == nil || second.Receipt.BeforeSHA256 == nil || *second.Receipt.BeforeSHA256 != first.Receipt.AfterSHA256 || second.Origin.Operation != "edit" || second.Receipt.Replacements != 1 {
		t.Fatal("edit preimage lost")
	}
	if out := connectorMutationInvoke(t, s, "computer.workspace.write", "write-operation", in); out.Status != "unknown" || native.calls != 2 || journal.admits != 2 {
		t.Fatal("duplicate executed or became retryable")
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "read-current", OperationId: "write-operation", WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath}
	result := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if result.Execution != read.Execution || result.CallId != read.CallId || result.Origin != first.Origin || result.Execution == result.Origin.Execution || result.Receipt.AfterSHA256 != first.Receipt.AfterSHA256 || native.calls != 2 || journal.admits != 2 || journal.loads != 0 {
		t.Fatal("retained observation rewrote original or executed again")
	}
}

func TestConnectorRemoveWireRetainsOriginalResultWithoutReplay(t *testing.T) {
	s, _, journal, native, launch := connectorMutationFixture(t)
	in := wire.ComputerConnectorRemove{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "remove-call", WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64)}
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.remove", "remove-operation", in))
	if first.Receipt != nil || first.RemoveReceipt == nil || first.RemoveReceipt.BeforeSHA256 != in.ExpectedSHA256 || first.Origin.Operation != "remove" {
		t.Fatal("remove receipt was crossed or replaced")
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "observe-call", OperationId: "remove-operation", WorkspaceId: "work", RelativePath: "note.md"}
	observed := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if observed.RemoveReceipt == nil || *observed.RemoveReceipt != *first.RemoveReceipt || observed.Origin != first.Origin || native.calls != 1 || journal.admits != 1 {
		t.Fatal("remove replayed or original receipt lost")
	}
}

func TestConnectorRemoveRequiresWriteGrantAndApprovedTarget(t *testing.T) {
	for _, mode := range []string{"read-only", "outside"} {
		t.Run(mode, func(t *testing.T) {
			s, access, journal, native, _ := connectorMutationFixture(t)
			in := wire.ComputerConnectorRemove{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "remove", WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64)}
			if mode == "read-only" {
				access.approval.Workspaces[0].Access = authority.ReadAccess
				access.PutApproval(access.approval)
			} else {
				in.WorkspaceId = "unapproved"
			}
			out := connectorMutationInvoke(t, s, "computer.workspace.remove", "denied-remove", in)
			if out.Status == "ok" || native.calls != 0 || journal.admits != 0 {
				t.Fatal("unapproved removal reached mutation owner")
			}
		})
	}
}

func TestConnectorRemoveLostPublicationStaysMemoryOnly(t *testing.T) {
	s, _, journal, native, launch := connectorMutationFixture(t)
	journal.saveFault = "after"
	in := wire.ComputerConnectorRemove{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "remove", WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64)}
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.remove", "remove-operation", in))
	if first.Publication != "memory_only" || first.RemoveReceipt == nil {
		t.Fatal("uncertain publication promoted")
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "observe", OperationId: "remove-operation", WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath}
	observed := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if observed.Publication != "memory_only" || observed.RemoveReceipt == nil || observed.Origin != first.Origin || native.calls != 1 || journal.admits != 1 {
		t.Fatal("lost removal publication upgraded or replayed")
	}
}

func TestConnectorMutationWireRejectsEveryCrossedExecution(t *testing.T) {
	changes := []func(*wire.ComputerConnectorExecution){
		func(v *wire.ComputerConnectorExecution) { v.OwnerId = "other" }, func(v *wire.ComputerConnectorExecution) { v.SessionId = "other" },
		func(v *wire.ComputerConnectorExecution) { v.TaskId = "other" }, func(v *wire.ComputerConnectorExecution) { v.TaskEpoch = "2" },
		func(v *wire.ComputerConnectorExecution) { v.ParticipantId = "other" }, func(v *wire.ComputerConnectorExecution) { v.TurnId = "other" },
		func(v *wire.ComputerConnectorExecution) { v.Generation = "2" },
	}
	for _, change := range changes {
		s, _, journal, native, _ := connectorMutationFixture(t)
		in := connectorWireWrite(s)
		change(&in.Execution)
		if out := connectorMutationInvoke(t, s, "computer.workspace.write", "operation", in); out.Status == "ok" || native.calls != 0 || journal.admits != 0 || len(s.mutations.operations) != 0 {
			t.Fatal("request selected different execution")
		}
		read := wire.ComputerConnectorMutationRead{Execution: in.Execution, CallId: "observe", OperationId: "operation", WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath}
		if out := connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read); out.Status == "ok" || journal.loads != 0 {
			t.Fatal("foreign observation read journal")
		}
	}
}

func TestConnectorMutationWireRejectsMalformedBeforeOwner(t *testing.T) {
	for _, variant := range []string{"no-operation", "extra-authority", "duplicate", "invalid-unicode", "utf8-bytes", "escaped-body", "empty-edits", "excess-edits", "read-effect"} {
		t.Run(variant, func(t *testing.T) {
			s, _, journal, native, _ := connectorMutationFixture(t)
			in := connectorWireWrite(s)
			method, operation := "computer.workspace.write", "operation"
			var input any = in
			switch variant {
			case "no-operation":
				operation = ""
			case "utf8-bytes":
				in.Content = strings.Repeat("界", 87382)
				input = in
			case "escaped-body":
				in.Content = strings.Repeat("\x01", 90000)
				input = in
			case "empty-edits", "excess-edits":
				method = "computer.workspace.edit"
				edits := []wire.ComputerTextEdit{}
				if variant == "excess-edits" {
					for i := 0; i < 257; i++ {
						edits = append(edits, wire.ComputerTextEdit{OldText: "x", NewText: "y"})
					}
				}
				input = wire.ComputerConnectorEdit{Execution: in.Execution, CallId: in.CallId, WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath, ExpectedSHA256: strings.Repeat("a", 64), Edits: edits}
			case "read-effect":
				method = "computer.workspace.mutation.read"
				input = wire.ComputerConnectorMutationRead{Execution: in.Execution, CallId: in.CallId, WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath, OperationId: "original"}
			}
			raw, _ := json.Marshal(input)
			switch variant {
			case "extra-authority":
				raw = append([]byte(`{"ownerId":"foreign",`), raw[1:]...)
			case "duplicate":
				raw = append([]byte(`{"workspaceId":"work",`), raw[1:]...)
			case "invalid-unicode":
				raw = []byte(strings.Replace(string(raw), `"new"`, `"\ud800"`, 1))
			}
			out, err := s.slotNow().Transport().(*connectorEndpointFixture).methods[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: raw})
			if err != nil || out == nil || out.Status == "ok" || journal.admits != 0 || journal.loads != 0 || native.calls != 0 || len(s.mutations.operations) != 0 {
				t.Fatal("invalid request reached owner", out, err)
			}
		})
	}
}

func TestConnectorMutationWireRequiresSelectedOwnerAndCurrentWrite(t *testing.T) {
	s, _, _, endpoint, launch := newConnectorFixture(t)
	if _, err := s.Open(context.Background(), "open", launch); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"} {
		if endpoint.methods[name].Handle != nil {
			t.Fatal("unowned mutation route exposed")
		}
	}
	s, access, journal, native, _ := connectorMutationFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read}
	access.approval.Workspaces[0].Access = authority.ReadAccess
	access.PutApproval(access.approval)
	if out := connectorMutationInvoke(t, s, "computer.workspace.write", "denied", connectorWireWrite(s)); out.Status == "ok" || native.calls != 0 || journal.admits != 0 {
		t.Fatal("read approval became write authority")
	}
}

func TestConnectorMutationWireKeepsLostPublicationAndClosedSlot(t *testing.T) {
	s, _, journal, native, launch := connectorMutationFixture(t)
	journal.saveFault = "after"
	in := connectorWireWrite(s)
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.write", "operation", in))
	if first.Publication != "memory_only" || first.Phase != "completed" {
		t.Fatal("lost publication promoted")
	}
	old := s.slotNow().Transport().(*connectorEndpointFixture).methods["computer.workspace.write"]
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "read", OperationId: "operation", WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath}
	result := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if result.Publication != "memory_only" || result.Origin != first.Origin || journal.loads != 0 || native.calls != 1 || s.mutations.freezeForRetirement() == nil {
		t.Fatal("lost ACK upgraded on reconnect")
	}
	data, _ := json.Marshal(in)
	out, err := old.Handle(context.Background(), desktop.Request{OperationID: "stale-slot", Body: data})
	if err != nil || out == nil || out.Status == "ok" || native.calls != 1 || journal.admits != 1 {
		t.Fatal("closed slot admitted effect")
	}
}

func TestConnectorMutationWireRejectsCrossedResult(t *testing.T) {
	s, _, _, _, _ := connectorMutationFixture(t)
	in := connectorWriteFixture()
	original, err := s.mutate(context.Background(), s.slotNow(), "operation", "call", in)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*mutationct.ConnectorResponse){
		func(v *mutationct.ConnectorResponse) { v.OperationID = "crossed" },
		func(v *mutationct.ConnectorResponse) { v.Origin.CallID = "crossed" },
		func(v *mutationct.ConnectorResponse) { v.Origin.ConnectorGeneration++ },
		func(v *mutationct.ConnectorResponse) { v.ComputerGeneration++ },
		func(v *mutationct.ConnectorResponse) { v.Phase = "failed" },
		func(v *mutationct.ConnectorResponse) { v.Receipt.Bytes = 8*1024*1024 + 1 },
		func(v *mutationct.ConnectorResponse) { v.Receipt.Replacements = 1 },
		func(v *mutationct.ConnectorResponse) { hash := strings.Repeat("b", 64); v.Receipt.BeforeSHA256 = &hash },
	} {
		copy := *original
		receipt := *original.Receipt
		copy.Receipt = &receipt
		change(&copy)
		if out, err := connectorMutationWireResult(s.slotNow(), "call", "operation", in.WorkspaceID, "note.md", in.Operation, &copy); err == nil || out != nil {
			t.Fatal("crossed result accepted")
		}
	}
}

func TestConnectorMutationWireLateDisclosureIsUnknown(t *testing.T) {
	s, access, journal, native, launch := connectorMutationFixture(t)
	native.after = func() { access.clock.now = access.clock.now.Add(16 * time.Second) }
	in := connectorWireWrite(s)
	out := connectorMutationInvoke(t, s, "computer.workspace.write", "operation", in)
	if out.Status != "unknown" || journal.saves != 1 || native.calls != 1 || s.mutations.operations["operation"].settled {
		t.Fatalf("possible effect misclassified: status=%s code=%s saves=%d native=%d", out.Status, out.Code, journal.saves, native.calls)
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "observe", OperationId: "operation", WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath}
	result := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if result.Phase != "completed" || result.Publication != "durable" || result.Origin.CallId != in.CallId || native.calls != 1 || journal.loads != 0 {
		t.Fatal("unknown delivery lost original completed result")
	}
}

func TestConnectorMutationWireEditArrayBoundary(t *testing.T) {
	for _, count := range []int{128, 129, 256, 257} {
		s, _, _, native, _ := connectorMutationFixture(t)
		in := connectorWireWrite(s)
		edits := make([]wire.ComputerTextEdit, count)
		for i := range edits {
			edits[i] = wire.ComputerTextEdit{OldText: "old-" + desktop.Decimal(uint64(i)), NewText: "new-" + desktop.Decimal(uint64(i))}
		}
		edit := wire.ComputerConnectorEdit{Execution: in.Execution, CallId: in.CallId, WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath, ExpectedSHA256: strings.Repeat("a", 64), Edits: edits}
		out := connectorMutationInvoke(t, s, "computer.workspace.edit", "operation", edit)
		if count <= 256 {
			if out.Status != "ok" || native.calls != 1 {
				t.Fatalf("valid %d-edit request refused: %s/%s", count, out.Status, out.Code)
			}
		} else if out.Status == "ok" || native.calls != 0 {
			t.Fatal("257 edits admitted")
		}
	}
}

func TestConnectorMutationWireUnapprovedTargetRefusesBeforeIntent(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	in := connectorWireWrite(s)
	in.WorkspaceId = "unapproved"
	out := connectorMutationInvoke(t, s, "computer.workspace.write", "unapproved-target", in)
	if out.Status != "refused" || journal.admits != 0 || journal.saves != 0 || native.calls != 0 {
		t.Fatalf("known policy refusal reported possible effect: %s/%s", out.Status, out.Code)
	}
	in.WorkspaceId = "work"
	if out := connectorMutationInvoke(t, s, "computer.workspace.write", "unapproved-target", in); out.Status == "ok" || journal.admits != 0 || native.calls != 0 {
		t.Fatal("known refused operation was repurposed")
	}
	if s.mutations.freezeForRetirement() != nil {
		t.Fatal("known pre-intent target refusal blocked ordinary retirement")
	}
}

func readOnlyConnectorFixture(t *testing.T, change func(*authority.Approval)) (*computerConnector, *chatMutationJournal, *chatMutationNative) {
	t.Helper()
	s, access, _, _, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read}
	access.approval.Workspaces[0].Access = authority.ReadAccess
	if change != nil {
		change(&access.approval)
	}
	access.PutApproval(access.approval)
	s.root.publication.approval = access.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	var err error
	if s.mutations, err = settingsMutationIngress(s.root, deps); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(context.Background(), "open", in); err != nil {
		t.Fatal(err)
	}
	return s, journal, native
}

// The owner's Read only setting is the one refusal with an owner remedy. It keeps
// the original code and never-retry semantics, and nothing reaches the owner.
func TestConnectorMutationWireExplainsReadOnlyWorkspace(t *testing.T) {
	remove := func(s *computerConnector) (string, any) {
		return "computer.workspace.remove", wire.ComputerConnectorRemove{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "remove", WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64)}
	}
	edit := func(s *computerConnector) (string, any) {
		return "computer.workspace.edit", wire.ComputerConnectorEdit{Execution: connectordesktop.ExecutionToWire(s.slotNow().Opened().Execution), CallId: "edit", WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("a", 64), Edits: []wire.ComputerTextEdit{{OldText: "a", NewText: "b"}}}
	}
	write := func(s *computerConnector) (string, any) { return "computer.workspace.write", connectorWireWrite(s) }
	unapproved := func(s *computerConnector) (string, any) {
		in := connectorWireWrite(s)
		in.WorkspaceId = "unapproved"
		return "computer.workspace.write", in
	}
	excluded := func(a *authority.Approval) {
		a.Capabilities = append(a.Capabilities, authority.Write)
		a.Workspaces[0].Access = authority.WriteAccess
		a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: a.Workspaces[0].Root + "/note.md"}}
	}
	// Another workspace is writable, so the connector holds Write and the
	// refusal comes from the mutation contract's own policy check.
	mixed := func(a *authority.Approval) {
		a.Capabilities = append(a.Capabilities, authority.Write)
		a.Workspaces = append(a.Workspaces, authority.ApprovedWorkspace{WorkspaceID: "notes", Root: "/notes", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "3"}})
	}
	cases := []struct {
		name, code, reason string
		change             func(*authority.Approval)
		request            func(*computerConnector) (string, any)
	}{
		{"write in a Read only workspace beside a writable one", "AUTHORITY_PATH_DENIED", "workspace_read_only", mixed, write},
		{"edit in a Read only workspace beside a writable one", "AUTHORITY_PATH_DENIED", "workspace_read_only", mixed, edit},
		{"remove in a Read only workspace beside a writable one", "AUTHORITY_PATH_DENIED", "workspace_read_only", mixed, remove},
		{"write with every workspace read only", "AUTHORITY_CAPABILITY_DENIED", "workspace_read_only", nil, write},
		{"edit with every workspace read only", "AUTHORITY_CAPABILITY_DENIED", "workspace_read_only", nil, edit},
		{"remove with every workspace read only", "AUTHORITY_CAPABILITY_DENIED", "workspace_read_only", nil, remove},
		{"unapproved workspace is not Read only", "AUTHORITY_CAPABILITY_DENIED", "", nil, unapproved},
		{"excluded path in a writable workspace", "AUTHORITY_PATH_DENIED", "", excluded, write},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, journal, native := readOnlyConnectorFixture(t, tc.change)
			method, in := tc.request(s)
			out := connectorMutationInvoke(t, s, method, "read-only-"+strings.ReplaceAll(tc.name, " ", "-"), in)
			if out.Status != "refused" || out.Code != tc.code || out.RefusalReason != tc.reason {
				t.Fatalf("got %s/%s/%q, want refused/%s/%q", out.Status, out.Code, out.RefusalReason, tc.code, tc.reason)
			}
			if native.calls != 0 || journal.admits != 0 || journal.saves != 0 {
				t.Fatal("refused write reached the mutation owner")
			}
		})
	}
}
