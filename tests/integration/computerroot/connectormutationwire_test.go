package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// Actual registered wire handlers and Go owners; the endpoint, filesystem and
// journal are injected. This is not native/socket/normal-app acceptance.
func connectorMutationInvoke(t *testing.T, s *computerConnector, method, operation string, in any) *envelope.Outcome {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	handler := connectorEndpointOf(t, s).methods[method]
	if handler.Handle == nil {
		t.Fatal("missing registered mutation route", method)
	}
	out, err := handler.Handle(context.Background(), envelope.Request{
		RequestID:   "request",
		OperationID: operation,
		Body:        body,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func connectorWireWrite(t *testing.T, s *computerConnector) wire.ComputerConnectorWrite {
	t.Helper()
	return wire.ComputerConnectorWrite{
		Execution:    connectorEndpointOf(t, s).current(t).Execution,
		CallId:       "write-call",
		WorkspaceId:  "work",
		RelativePath: "note.md",
		Content:      "new",
	}
}

func connectorWireResult(t *testing.T, out *envelope.Outcome) wire.ComputerConnectorMutationResponse {
	t.Helper()
	var result wire.ComputerConnectorMutationResponse
	if out == nil || out.Status != "ok" || wire.Validate("ComputerConnectorMutationResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil {
		t.Fatal("invalid mutation reply", out)
	}
	return result
}

func TestConnectorMutationWireRoundTripAndReadAfterReconnect(t *testing.T) {
	s, _, journal, native, launch := connectorMutationFixture(t)
	in := connectorWireWrite(t, s)
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.write", "write-operation", in))
	if first.Origin.Binding != connectorEndpointOf(t, s).current(t).Endpoint.Binding || first.Origin.Execution != in.Execution || first.Origin.CallId != in.CallId || first.Receipt == nil || first.Receipt.Operation != "write" || first.Origin.Binding.ConnectorGeneration != "9007199254740993" {
		t.Fatal("crossed original write")
	}
	edit := wire.ComputerConnectorEdit{
		Execution:      in.Execution,
		CallId:         "edit-call",
		WorkspaceId:    in.WorkspaceId,
		RelativePath:   in.RelativePath,
		ExpectedSHA256: first.Receipt.AfterSHA256,
		Edits: []wire.ComputerTextEdit{{
			OldText: "new",
			NewText: "edited",
		}},
	}
	second := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.edit", "edit-operation", edit))
	if second.Receipt == nil || second.Receipt.BeforeSHA256 == nil || *second.Receipt.BeforeSHA256 != first.Receipt.AfterSHA256 || second.Origin.Operation != "edit" || second.Receipt.Replacements != 1 {
		t.Fatal("edit preimage lost")
	}
	if out := connectorMutationInvoke(t, s, "computer.workspace.write", "write-operation", in); out.Status != "unknown" || native.calls != 2 || journal.admits != 2 {
		t.Fatal("duplicate executed or became retryable")
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{
		Execution:    connectorEndpointOf(t, s).current(t).Execution,
		CallId:       "read-current",
		OperationId:  "write-operation",
		WorkspaceId:  in.WorkspaceId,
		RelativePath: in.RelativePath,
	}
	result := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if result.Execution != read.Execution || result.CallId != read.CallId || result.Origin != first.Origin || result.Execution == result.Origin.Execution || result.Receipt.AfterSHA256 != first.Receipt.AfterSHA256 || native.calls != 2 || journal.admits != 2 || journal.loads != 0 {
		t.Fatal("retained observation rewrote original or executed again")
	}
}

func TestConnectorRemoveWireRetainsOriginalResultWithoutReplay(t *testing.T) {
	s, _, journal, native, launch := connectorMutationFixture(t)
	in := wire.ComputerConnectorRemove{
		Execution:      connectorEndpointOf(t, s).current(t).Execution,
		CallId:         "remove-call",
		WorkspaceId:    "work",
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("a", 64),
	}
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.remove", "remove-operation", in))
	if first.Receipt != nil || first.RemoveReceipt == nil || first.RemoveReceipt.BeforeSHA256 != in.ExpectedSHA256 || first.Origin.Operation != "remove" {
		t.Fatal("remove receipt was crossed or replaced")
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{
		Execution:    connectorEndpointOf(t, s).current(t).Execution,
		CallId:       "observe-call",
		OperationId:  "remove-operation",
		WorkspaceId:  "work",
		RelativePath: "note.md",
	}
	observed := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if observed.RemoveReceipt == nil || *observed.RemoveReceipt != *first.RemoveReceipt || observed.Origin != first.Origin || native.calls != 1 || journal.admits != 1 {
		t.Fatal("remove replayed or original receipt lost")
	}
}

func TestConnectorRemoveRequiresWriteGrantAndApprovedTarget(t *testing.T) {
	for _, mode := range []string{"read-only", "outside"} {
		t.Run(mode, func(t *testing.T) {
			s, access, journal, native, _ := connectorMutationFixture(t)
			in := wire.ComputerConnectorRemove{
				Execution:      connectorEndpointOf(t, s).current(t).Execution,
				CallId:         "remove",
				WorkspaceId:    "work",
				RelativePath:   "note.md",
				ExpectedSHA256: strings.Repeat("a", 64),
			}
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
	in := wire.ComputerConnectorRemove{
		Execution:      connectorEndpointOf(t, s).current(t).Execution,
		CallId:         "remove",
		WorkspaceId:    "work",
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("a", 64),
	}
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.remove", "remove-operation", in))
	if first.Publication != "memory_only" || first.RemoveReceipt == nil {
		t.Fatal("uncertain publication promoted")
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{
		Execution:    connectorEndpointOf(t, s).current(t).Execution,
		CallId:       "observe",
		OperationId:  "remove-operation",
		WorkspaceId:  in.WorkspaceId,
		RelativePath: in.RelativePath,
	}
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
		in := connectorWireWrite(t, s)
		change(&in.Execution)
		if out := connectorMutationInvoke(t, s, "computer.workspace.write", "operation", in); out.Status == "ok" || native.calls != 0 || journal.admits != 0 || ledgerSize(s.mutations()) != 0 {
			t.Fatal("request selected different execution")
		}
		read := wire.ComputerConnectorMutationRead{
			Execution:    in.Execution,
			CallId:       "observe",
			OperationId:  "operation",
			WorkspaceId:  in.WorkspaceId,
			RelativePath: in.RelativePath,
		}
		if out := connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read); out.Status == "ok" || journal.loads != 0 {
			t.Fatal("foreign observation read journal")
		}
	}
}

func TestConnectorMutationWireRejectsMalformedBeforeOwner(t *testing.T) {
	for _, variant := range []string{"no-operation", "extra-authority", "duplicate", "invalid-unicode", "utf8-bytes", "escaped-body", "empty-edits", "excess-edits", "read-effect"} {
		t.Run(variant, func(t *testing.T) {
			s, _, journal, native, _ := connectorMutationFixture(t)
			in := connectorWireWrite(t, s)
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
						edits = append(edits, wire.ComputerTextEdit{
							OldText: "x",
							NewText: "y",
						})
					}
				}
				input = wire.ComputerConnectorEdit{
					Execution:      in.Execution,
					CallId:         in.CallId,
					WorkspaceId:    in.WorkspaceId,
					RelativePath:   in.RelativePath,
					ExpectedSHA256: strings.Repeat("a", 64),
					Edits:          edits,
				}
			case "read-effect":
				method = "computer.workspace.mutation.read"
				input = wire.ComputerConnectorMutationRead{
					Execution:    in.Execution,
					CallId:       in.CallId,
					WorkspaceId:  in.WorkspaceId,
					RelativePath: in.RelativePath,
					OperationId:  "original",
				}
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
			out, err := connectorEndpointOf(t, s).methods[method].Handle(context.Background(), envelope.Request{
				OperationID: operation,
				Body:        raw,
			})
			if err != nil || out == nil || out.Status == "ok" || journal.admits != 0 || journal.loads != 0 || native.calls != 0 || ledgerSize(s.mutations()) != 0 {
				t.Fatal("invalid request reached owner", out, err)
			}
		})
	}
}

func TestConnectorMutationWireRequiresSelectedOwnerAndCurrentWrite(t *testing.T) {
	s, _, _, endpoint, launch := newConnectorFixture(t)
	connectorOpen(t, s, "open", launch)
	for _, name := range []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"} {
		if endpoint.methods[name].Handle != nil {
			t.Fatal("unowned mutation route exposed")
		}
	}
	s, access, journal, native, _ := connectorMutationFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read}
	access.approval.Workspaces[0].Access = authority.ReadAccess
	access.PutApproval(access.approval)
	if out := connectorMutationInvoke(t, s, "computer.workspace.write", "denied", connectorWireWrite(t, s)); out.Status == "ok" || native.calls != 0 || journal.admits != 0 {
		t.Fatal("read approval became write authority")
	}
}

func TestConnectorMutationWireKeepsLostPublicationAndClosedSlot(t *testing.T) {
	s, _, journal, native, launch := connectorMutationFixture(t)
	journal.saveFault = "after"
	in := connectorWireWrite(t, s)
	first := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.write", "operation", in))
	if first.Publication != "memory_only" || first.Phase != "completed" {
		t.Fatal("lost publication promoted")
	}
	old := connectorEndpointOf(t, s).methods["computer.workspace.write"]
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{
		Execution:    connectorEndpointOf(t, s).current(t).Execution,
		CallId:       "read",
		OperationId:  "operation",
		WorkspaceId:  in.WorkspaceId,
		RelativePath: in.RelativePath,
	}
	result := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if result.Publication != "memory_only" || result.Origin != first.Origin || journal.loads != 0 || native.calls != 1 || s.mutations().freezeForRetirement() == nil {
		t.Fatal("lost ACK upgraded on reconnect")
	}
	data, _ := json.Marshal(in)
	out, err := old.Handle(context.Background(), envelope.Request{
		OperationID: "stale-slot",
		Body:        data,
	})
	if err != nil || out == nil || out.Status == "ok" || native.calls != 1 || journal.admits != 1 {
		t.Fatal("closed slot admitted effect")
	}
}

func TestConnectorMutationWireRejectsCrossedResult(t *testing.T) {
	s, _, _, _, _ := connectorMutationFixture(t)
	in := connectorWriteFixture()
	original, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "operation", "call", in)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*mutation.ConnectorOutcome){
		func(v *mutation.ConnectorOutcome) { v.OperationID = "crossed" },
		func(v *mutation.ConnectorOutcome) { v.Origin.CallID = "crossed" },
		func(v *mutation.ConnectorOutcome) { v.Origin.ConnectorGeneration++ },
		func(v *mutation.ConnectorOutcome) { v.ComputerGeneration++ },
		func(v *mutation.ConnectorOutcome) { v.Phase = "failed" },
		func(v *mutation.ConnectorOutcome) { v.Receipt.Bytes = 8*1024*1024 + 1 },
		func(v *mutation.ConnectorOutcome) { v.Receipt.Replacements = 1 },
		func(v *mutation.ConnectorOutcome) {
			hash := strings.Repeat("b", 64)
			v.Receipt.BeforeSHA256 = &hash
		},
	} {
		copy := *original
		receipt := *original.Receipt
		copy.Receipt = &receipt
		change(&copy)
		if out, err := connectorMutationWireResult(connectorSlotHandle(t, s), "call", "operation", in.WorkspaceID, "note.md", in.Operation, &copy); err == nil || out != nil {
			t.Fatal("crossed result accepted")
		}
	}
}

func TestConnectorMutationWireLateDisclosureIsUnknown(t *testing.T) {
	s, access, journal, native, launch := connectorMutationFixture(t)
	native.after = func() { access.clock.now = access.clock.now.Add(16 * time.Second) }
	in := connectorWireWrite(t, s)
	out := connectorMutationInvoke(t, s, "computer.workspace.write", "operation", in)
	if out.Status != "unknown" || journal.saves != 1 || native.calls != 1 || ledgerSettled(s.mutations(), "operation") {
		t.Fatalf("possible effect misclassified: status=%s code=%s saves=%d native=%d", out.Status, out.Code, journal.saves, native.calls)
	}
	reconnectMutationFixture(t, s, launch)
	read := wire.ComputerConnectorMutationRead{
		Execution:    connectorEndpointOf(t, s).current(t).Execution,
		CallId:       "observe",
		OperationId:  "operation",
		WorkspaceId:  in.WorkspaceId,
		RelativePath: in.RelativePath,
	}
	result := connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read))
	if result.Phase != "completed" || result.Publication != "durable" || result.Origin.CallId != in.CallId || native.calls != 1 || journal.loads != 0 {
		t.Fatal("unknown delivery lost original completed result")
	}
}

func TestConnectorMutationWireEditArrayBoundary(t *testing.T) {
	for _, count := range []int{128, 129, 256, 257} {
		s, _, _, native, _ := connectorMutationFixture(t)
		in := connectorWireWrite(t, s)
		edits := make([]wire.ComputerTextEdit, count)
		for i := range edits {
			edits[i] = wire.ComputerTextEdit{
				OldText: "old-" + envelope.Decimal(uint64(i)),
				NewText: "new-" + envelope.Decimal(uint64(i)),
			}
		}
		edit := wire.ComputerConnectorEdit{
			Execution:      in.Execution,
			CallId:         in.CallId,
			WorkspaceId:    in.WorkspaceId,
			RelativePath:   in.RelativePath,
			ExpectedSHA256: strings.Repeat("a", 64),
			Edits:          edits,
		}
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
	in := connectorWireWrite(t, s)
	in.WorkspaceId = "unapproved"
	out := connectorMutationInvoke(t, s, "computer.workspace.write", "unapproved-target", in)
	if out.Status != "refused" || journal.admits != 0 || journal.saves != 0 || native.calls != 0 {
		t.Fatalf("known policy refusal reported possible effect: %s/%s", out.Status, out.Code)
	}
	in.WorkspaceId = "work"
	if out := connectorMutationInvoke(t, s, "computer.workspace.write", "unapproved-target", in); out.Status == "ok" || journal.admits != 0 || native.calls != 0 {
		t.Fatal("known refused operation was repurposed")
	}
	if s.mutations().freezeForRetirement() != nil {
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
	in.Publication = s.root.approve(access.approval)
	deps, journal, native := chatMutationDependencies()
	var err error
	if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
		t.Fatal(err)
	}
	connectorOpen(t, s, "open", in)
	return s, journal, native
}

// The owner's Read only setting is the one refusal with an owner remedy. It keeps
// the original code and never-retry semantics, and nothing reaches the owner.
func TestConnectorMutationWireExplainsReadOnlyWorkspace(t *testing.T) {
	remove := func(s *computerConnector) (string, any) {
		return "computer.workspace.remove", wire.ComputerConnectorRemove{
			Execution:      connectorEndpointOf(t, s).current(t).Execution,
			CallId:         "remove",
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("a", 64),
		}
	}
	edit := func(s *computerConnector) (string, any) {
		return "computer.workspace.edit", wire.ComputerConnectorEdit{
			Execution:      connectorEndpointOf(t, s).current(t).Execution,
			CallId:         "edit",
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("a", 64),
			Edits: []wire.ComputerTextEdit{{
				OldText: "a",
				NewText: "b",
			}},
		}
	}
	w := func(s *computerConnector) (string, any) { return "computer.workspace.write", connectorWireWrite(t, s) }
	unapproved := func(s *computerConnector) (string, any) {
		in := connectorWireWrite(t, s)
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
		a.Workspaces = append(a.Workspaces, authority.ApprovedWorkspace{
			WorkspaceID: "notes",
			Root:        "/notes",
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "3",
			},
		})
	}
	cases := []struct {
		name    string
		code    string
		reason  string
		change  func(*authority.Approval)
		request func(*computerConnector) (string, any)
	}{
		{"write in a Read only workspace beside a writable one", "AUTHORITY_PATH_DENIED", "workspace_read_only", mixed, w},
		{"edit in a Read only workspace beside a writable one", "AUTHORITY_PATH_DENIED", "workspace_read_only", mixed, edit},
		{"remove in a Read only workspace beside a writable one", "AUTHORITY_PATH_DENIED", "workspace_read_only", mixed, remove},
		{"write with every workspace read only", "AUTHORITY_CAPABILITY_DENIED", "workspace_read_only", nil, w},
		{"edit with every workspace read only", "AUTHORITY_CAPABILITY_DENIED", "workspace_read_only", nil, edit},
		{"remove with every workspace read only", "AUTHORITY_CAPABILITY_DENIED", "workspace_read_only", nil, remove},
		{"unapproved workspace is not Read only", "AUTHORITY_CAPABILITY_DENIED", "", nil, unapproved},
		{"excluded path in a writable workspace", "AUTHORITY_PATH_DENIED", "", excluded, w},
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

// connectorMutationWireRequest is one request of each registered mutation
// route: three effects and the retained-result read.
type connectorMutationWireRequest struct {
	method    string
	operation string
	body      any
}

func connectorMutationWireRequests(execution wire.ComputerConnectorExecution, prefix string) []connectorMutationWireRequest {
	hash := strings.Repeat("a", 64)
	return []connectorMutationWireRequest{
		{"computer.workspace.write", prefix + "-write", wire.ComputerConnectorWrite{
			Execution:    execution,
			CallId:       "write-call",
			WorkspaceId:  "work",
			RelativePath: "note.md",
			Content:      "new",
		}},
		{"computer.workspace.edit", prefix + "-edit", wire.ComputerConnectorEdit{
			Execution:      execution,
			CallId:         "edit-call",
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: hash,
			Edits: []wire.ComputerTextEdit{{
				OldText: "a",
				NewText: "b",
			}},
		}},
		{"computer.workspace.remove", prefix + "-remove", wire.ComputerConnectorRemove{
			Execution:      execution,
			CallId:         "remove-call",
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: hash,
		}},
		{"computer.workspace.mutation.read", "", wire.ComputerConnectorMutationRead{
			Execution:    execution,
			CallId:       "read-call",
			OperationId:  prefix + "-original",
			WorkspaceId:  "work",
			RelativePath: "note.md",
		}},
	}
}

func connectorMutationWireHandle(ctx context.Context, methods map[string]envelope.Method, request connectorMutationWireRequest) (*envelope.Outcome, error) {
	raw, err := json.Marshal(request.body)
	if err != nil {
		return nil, err
	}
	return methods[request.method].Handle(ctx, envelope.Request{
		RequestID:   "request",
		OperationID: request.operation,
		Body:        raw,
	})
}

func connectorMutationWireMethods(t *testing.T, s *computerConnector) map[string]envelope.Method {
	t.Helper()
	return connectorEndpointOf(t, s).methods
}

// Every refusal of the slot comparison is the store-unavailable refusal, whatever
// part of the slot is wrong, and it happens before any claim, journal read or
// write, or native effect.
func TestConnectorMutationWireRefusesUnusableSlotWithStoreUnavailable(t *testing.T) {
	type arranged struct {
		ctx       context.Context
		methods   map[string]envelope.Method
		execution wire.ComputerConnectorExecution
	}
	scenarios := []struct {
		name  string
		setup func(t *testing.T, s *computerConnector, open wire.ComputerConnectorOpen, a *arranged)
	}{
		{"closing slot", func(t *testing.T, s *computerConnector, _ wire.ComputerConnectorOpen, _ *arranged) {
			connectorEndpointOf(t, s).closeFails(t, s)
		}},
		// The uncertain slot's own handler with its own execution: the
		// endpoint starts before the lost launch publication.
		{"startup uncertain slot", func(t *testing.T, s *computerConnector, _ wire.ComputerConnectorOpen, a *arranged) {
			a.execution = connectorUncertain(t, s).Execution
			a.methods = connectorMutationWireMethods(t, s)
		}},
		{"no current slot", func(t *testing.T, s *computerConnector, _ wire.ComputerConnectorOpen, _ *arranged) {
			connectorClose(t, s)
		}},
		{"old handler after Close and Open", func(t *testing.T, s *computerConnector, open wire.ComputerConnectorOpen, _ *arranged) {
			reconnectMutationFixture(t, s, open)
		}},
		{"new handler with the old execution", func(t *testing.T, s *computerConnector, open wire.ComputerConnectorOpen, a *arranged) {
			reconnectMutationFixture(t, s, open)
			a.methods = connectorMutationWireMethods(t, s)
		}},
		// Another slot object with the identical binding and execution is not
		// reachable through Open; the session test
		// TestConfirmMutationSlotConfirmsOnlyTheExactLiveSlot ("other slot
		// with equal state") pins its refusal.
		{"foreign mutation owner", func(_ *testing.T, s *computerConnector, _ wire.ComputerConnectorOpen, _ *arranged) {
			s.root.mutations.held.ID = mutationcap.RootOf(&ComputerIngress{})
		}},
		{"no mutation owner", func(_ *testing.T, s *computerConnector, _ wire.ComputerConnectorOpen, _ *arranged) {
			s.root.mutations = nil
		}},
		{"crossed execution", func(_ *testing.T, _ *computerConnector, _ wire.ComputerConnectorOpen, a *arranged) {
			a.execution.Generation = "2"
		}},
		{"cancelled context", func(_ *testing.T, _ *computerConnector, _ wire.ComputerConnectorOpen, a *arranged) {
			ctx, cancel := context.WithCancel(a.ctx)
			cancel()
			a.ctx = ctx
		}},
	}
	for _, scenario := range scenarios {
		for _, shape := range connectorMutationWireRequests(wire.ComputerConnectorExecution{}, "refused") {
			t.Run(scenario.name+"/"+shape.method, func(t *testing.T) {
				s, _, journal, native, open := connectorMutationFixture(t)
				mutations := s.mutations() // a scenario may detach the owner
				a := arranged{
					ctx:       context.Background(),
					methods:   connectorMutationWireMethods(t, s),
					execution: connectorEndpointOf(t, s).current(t).Execution,
				}
				scenario.setup(t, s, open, &a)
				var request connectorMutationWireRequest
				for _, candidate := range connectorMutationWireRequests(a.execution, "refused") {
					if candidate.method == shape.method {
						request = candidate
					}
				}
				out, err := connectorMutationWireHandle(a.ctx, a.methods, request)
				if scenario.name == "cancelled context" {
					// The method never began: the pipe reports unknown.
					if out != nil || !errors.Is(err, context.Canceled) {
						t.Fatal("a caller that left was answered", out, err)
					}
				} else if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
					t.Fatal("unusable slot not refused as store unavailable", out, err)
				}
				if native.calls != 0 || journal.admits != 0 || journal.saves != 0 || journal.loads != 0 || ledgerSize(mutations) != 0 {
					t.Fatal("refused request reached the mutation owner")
				}
				if request.operation != "" && s.root.claim(request.operation) != nil {
					t.Fatal("refused request consumed its operation ID")
				}
			})
		}
	}
}

// After Close and Open the new slot's handlers serve the new execution, and the
// old handlers of the closed slot stay refused.
func TestConnectorMutationWireServesOnlyTheCurrentSlotAfterReopen(t *testing.T) {
	s, _, journal, native, open := connectorMutationFixture(t)
	old := connectorMutationWireMethods(t, s)
	oldExecution := connectorEndpointOf(t, s).current(t).Execution
	reconnectMutationFixture(t, s, open)
	current := connectorMutationWireMethods(t, s)
	execution := connectorEndpointOf(t, s).current(t).Execution
	if execution == oldExecution {
		t.Fatal("reopen kept the execution")
	}
	if out, err := connectorMutationWireHandle(context.Background(), old, connectorMutationWireRequests(oldExecution, "old")[0]); err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || native.calls != 0 || journal.admits != 0 {
		t.Fatal("closed slot's handler served", out, err)
	}
	out, err := connectorMutationWireHandle(context.Background(), current, connectorMutationWireRequests(execution, "new")[0])
	if err != nil || out == nil {
		t.Fatal("current handler failed", err)
	}
	if result := connectorWireResult(t, out); result.Execution != execution || native.calls != 1 || journal.admits != 1 {
		t.Fatal("current handler did not serve the new execution", result.Execution, native.calls)
	}
}

// The admission is held only for the slot comparison. Every journal and native
// effect of the three mutations, and the journal read of the retained-result
// observation, runs with the admission free.
func TestConnectorMutationWireReleasesAdmissionBeforeAnyEffect(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	var probes []int
	record := func() { probes = append(probes, connectorAdmissionHeld(s)) }
	journal.beforeAdmit, native.after = record, record
	methods := connectorMutationWireMethods(t, s)
	execution := connectorEndpointOf(t, s).current(t).Execution
	for _, request := range connectorMutationWireRequests(execution, "span")[:3] {
		probes = nil
		out, err := connectorMutationWireHandle(context.Background(), methods, request)
		if err != nil || out == nil || out.Status != "ok" {
			t.Fatal(request.method, "failed", out, err)
		}
		if len(probes) != 2 || probes[0] != 0 || probes[1] != 0 {
			t.Fatal(request.method, "ran an effect under the admission", probes)
		}
	}
	probing := &mutationAdmissionProbe{
		chatMutationJournal: journal,
		probe:               record,
	}
	s.mutations().dependencies.Repository = probing
	probes = nil
	out, err := connectorMutationWireHandle(context.Background(), methods, connectorMutationWireRequests(execution, "unseen")[3])
	if err != nil || out == nil || probing.loads == 0 {
		t.Fatal("observation did not read the journal", out, err)
	}
	for _, held := range probes {
		if held != 0 {
			t.Fatal("observation read the journal under the admission", probes)
		}
	}
}

// mutationAdmissionProbe runs probe at the journal read of an observation.
type mutationAdmissionProbe struct {
	*chatMutationJournal
	probe func()
	loads int
}

func (p *mutationAdmissionProbe) LoadMutation(ctx context.Context, key mutation.Identity) (*mutation.State, error) {
	p.loads++
	p.probe()
	return p.chatMutationJournal.LoadMutation(ctx, key)
}

// Each mutation route waits for the admission. A waiter whose context ends
// while it waits is refused with store unavailable and changes nothing; with a
// live context it proceeds after release.
func TestConnectorMutationWireWaitsForAdmission(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	methods := connectorMutationWireMethods(t, s)
	execution := connectorEndpointOf(t, s).current(t).Execution
	original := connectorMutationWireRequests(execution, "gate")[0]
	if out, err := connectorMutationWireHandle(context.Background(), methods, original); err != nil || out == nil || out.Status != "ok" {
		t.Fatal("original write failed", out, err)
	}
	// The slot stays open: each call succeeds after release.
	state := func() string {
		return fmt.Sprint(native.calls, journal.admits, journal.saves, journal.loads, ledgerSize(s.mutations()))
	}
	read := connectorMutationWireRequests(execution, "gate")[3]
	read.body = wire.ComputerConnectorMutationRead{
		Execution:    execution,
		CallId:       "gate-read",
		OperationId:  original.operation,
		WorkspaceId:  "work",
		RelativePath: "note.md",
	}
	for _, request := range []connectorMutationWireRequest{connectorMutationWireRequests(execution, "gate-live")[0], connectorMutationWireRequests(execution, "gate-live")[1], connectorMutationWireRequests(execution, "gate-live")[2], read} {
		connectorGateExercise(t, s, request.method, state, func(ctx context.Context) connectorGateResult {
			out, err := connectorMutationWireHandle(ctx, methods, request)
			return connectorGateResult{
				out: out,
				err: err,
			}
		}, "outcome refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "outcome ok ")
	}
}

// A wire request is validated before the admission is taken: with the
// admission held elsewhere an invalid request is still refused at once, and the
// same request is refused identically with it free.
func TestConnectorMutationWireValidatesBeforeTakingAdmission(t *testing.T) {
	s, _, _, _, _ := connectorMutationFixture(t)
	methods := connectorMutationWireMethods(t, s)
	execution := connectorEndpointOf(t, s).current(t).Execution
	requests := connectorMutationWireRequests(execution, "invalid")
	invalid := []connectorMutationWireRequest{
		{requests[0].method, "", requests[0].body},
		{requests[1].method, requests[1].operation, wire.ComputerConnectorEdit{
			Execution:      execution,
			CallId:         "edit",
			WorkspaceId:    "work",
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("a", 64),
			Edits:          []wire.ComputerTextEdit{},
		}},
		{requests[2].method, requests[2].operation, json.RawMessage(`{"execution":{}}`)},
		{requests[3].method, "unexpected-effect", requests[3].body},
	}
	free := make([]string, len(invalid))
	for i, request := range invalid {
		out, err := connectorMutationWireHandle(context.Background(), methods, request)
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal(request.method, "invalid request not refused", out, err)
		}
		free[i] = out.Status + " " + out.Code
	}
	release, err := s.hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for i, request := range invalid {
		done := make(chan connectorGateResult, 1)
		go func() {
			out, err := connectorMutationWireHandle(context.Background(), methods, request)
			done <- connectorGateResult{
				out: out,
				err: err,
			}
		}()
		got := connectorGateResultOf(t, request.method, done)
		if got.err != nil || got.out == nil || got.out.Status+" "+got.out.Code != free[i] || connectorGateCount() != 0 {
			t.Fatal(request.method, "invalid request waited for the admission or changed", got.out, got.err)
		}
	}
}

// connectorExactOutcome compares a refused or unknown wire outcome field by
// field: status, code, both closed reasons and no data.
func connectorExactOutcome(t *testing.T, name string, got *envelope.Outcome, want envelope.Outcome) {
	t.Helper()
	if got == nil || got.Status != want.Status || got.Code != want.Code || got.RefusalReason != want.RefusalReason ||
		got.NativeRefusalReason != want.NativeRefusalReason || len(got.Data) != 0 {
		t.Fatalf("%s: outcome %+v, want %+v", name, got, want)
	}
}

// Every refusal and unknown outcome of the four connector mutation methods,
// with its exact wire bytes, the claim it leaves and the effects it reaches.
// A claim refusal leaves a settled record with that refusal, which a read of
// the same operation returns again.
func TestConnectorMutationWireExactOutcomePerRefusal(t *testing.T) {
	unknown := envelope.Outcome{
		Status: "unknown",
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
	}
	refused := func(code string) envelope.Outcome {
		return envelope.Outcome{
			Status: "refused",
			Code:   code,
		}
	}
	invalid := refused("invalid_ingress_request")
	mutated := func(s *computerConnector, id, path string, outcome ledger.Outcome) {
		endAttempt(writesLedger(s.mutations()), id, unranMutation(t, s, path), outcome)
	}
	read := func(s *computerConnector, id, path string) wire.ComputerConnectorMutationRead {
		return wire.ComputerConnectorMutationRead{
			Execution:    connectorEndpointOf(t, s).current(t).Execution,
			CallId:       "read-call",
			OperationId:  id,
			WorkspaceId:  "work",
			RelativePath: path,
		}
	}
	for _, tc := range []struct {
		name    string
		prepare func(*computerConnector, *chatMutationJournal)
		request func(*computerConnector) (method, operation string, body any)
		want    envelope.Outcome
		claimed bool
		effects int
	}{
		{
			name: "write-effectless",
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.write", "", connectorWireWrite(t, s)
			},
			want: invalid,
		},
		{
			name: "read-effect",
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "read-effect", read(s, "original", "note.md")
			},
			want: invalid,
		},
		{
			name: "edit-empty",
			request: func(s *computerConnector) (string, string, any) {
				in := connectorWireWrite(t, s)
				return "computer.workspace.edit", "edit-op", wire.ComputerConnectorEdit{
					Execution:      in.Execution,
					CallId:         "edit",
					WorkspaceId:    "work",
					RelativePath:   "note.md",
					ExpectedSHA256: strings.Repeat("a", 64),
					Edits:          []wire.ComputerTextEdit{},
				}
			},
			want: invalid,
		},
		{
			name: "write-crossed-execution",
			request: func(s *computerConnector) (string, string, any) {
				in := connectorWireWrite(t, s)
				in.Execution.TurnId = "other"
				return "computer.workspace.write", "crossed", in
			},
			want: refused("COMPUTER_AUTHORITY_STORE_UNAVAILABLE"),
		},
		{
			name: "read-crossed-execution",
			request: func(s *computerConnector) (string, string, any) {
				in := read(s, "original", "note.md")
				in.Execution.TurnId = "other"
				return "computer.workspace.mutation.read", "", in
			},
			want: refused("COMPUTER_AUTHORITY_STORE_UNAVAILABLE"),
		},
		{
			name: "write-unapproved-workspace",
			request: func(s *computerConnector) (string, string, any) {
				in := connectorWireWrite(t, s)
				in.WorkspaceId = "unapproved"
				return "computer.workspace.write", "unapproved", in
			},
			want:    refused("AUTHORITY_PATH_DENIED"),
			claimed: true,
		},
		{
			name: "write-claimed-elsewhere",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				if err := s.root.claim("claimed"); err != nil {
					t.Fatal(err)
				}
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.write", "claimed", connectorWireWrite(t, s)
			},
			want:    refused("COMPUTER_AUTHORITY_STORE_UNAVAILABLE"),
			claimed: true,
		},
		{
			name: "write-duplicate",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				endAttempt(commandsLedger(s.mutations()), "duplicate", new(commandcap.Attempt), settled)
				// The connector claims on a set of its own from here: a claim the
				// duplicate reaches would stay in it.
				probeConnectorClaims(t, s)
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.write", "duplicate", connectorWireWrite(t, s)
			},
			want: unknown,
		},
		{
			name: "write-frozen",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				if err := s.mutations().freezeForRetirement(); err != nil {
					t.Fatal(err)
				}
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.write", "frozen", connectorWireWrite(t, s)
			},
			want: unknown,
		},
		{
			name: "write-reserved",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				if !reserveRecovery(s) {
					t.Fatal("the settled ledger refused the reservation")
				}
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.write", "reserved", connectorWireWrite(t, s)
			},
			want: unknown,
		},
		{
			name: "write-draining",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				editLedgerState(s.mutations(), func(v *ledger.State) { v.Draining = true })
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.write", "draining", connectorWireWrite(t, s)
			},
			want:    envelope.Outcome{Status: "ok"},
			claimed: true,
			effects: 1,
		},
		{
			name: "write-unsettled",
			prepare: func(_ *computerConnector, journal *chatMutationJournal) {
				journal.admitFault = "after"
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.write", "unsettled", connectorWireWrite(t, s)
			},
			want:    unknown,
			claimed: true,
		},
		{
			name: "read-pending",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				admitAttempt(writesLedger(s.mutations()), "pending", unranMutation(t, s, "note.md"))
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "", read(s, "pending", "note.md")
			},
			want: refused("COMPUTER_MUTATION_IN_PROGRESS"),
		},
		{
			name: "read-other-path",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				mutated(s, "other-path", "other.md", settled)
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "", read(s, "other-path", "note.md")
			},
			want: refused("COMPUTER_MUTATION_OPERATION_CONFLICT"),
		},
		{
			name: "read-process-record",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				endAttempt(commandsLedger(s.mutations()), "process", new(commandcap.Attempt), settled)
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "", read(s, "process", "note.md")
			},
			want: refused("COMPUTER_MUTATION_OPERATION_CONFLICT"),
		},
		{
			name: "read-settings-record",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				endEdit(s.mutations(), "settings", settled)
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "", read(s, "settings", "note.md")
			},
			want: refused("COMPUTER_MUTATION_OPERATION_CONFLICT"),
		},
		{
			name: "read-refused-record",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				mutated(s, "refused", "note.md", ledger.Outcome{
					Failure: authority.Fail("AUTHORITY_PATH_DENIED", "task-grant"),
					Settled: true,
				})
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "", read(s, "refused", "note.md")
			},
			want: refused("AUTHORITY_PATH_DENIED"),
		},
		{
			name: "read-ownerless-record",
			prepare: func(s *computerConnector, _ *chatMutationJournal) {
				mutated(s, "ownerless", "note.md", settled)
			},
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "", read(s, "ownerless", "note.md")
			},
			want: refused("COMPUTER_INVALID_REQUEST"),
		},
		{
			name: "read-cold-absent",
			request: func(s *computerConnector) (string, string, any) {
				return "computer.workspace.mutation.read", "", read(s, "absent", "note.md")
			},
			want: refused("COMPUTER_MUTATION_OPERATION_NOT_FOUND"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, journal, native, _ := connectorMutationFixture(t)
			if tc.prepare != nil {
				tc.prepare(s, journal)
			}
			method, operation, body := tc.request(s)
			out := connectorMutationInvoke(t, s, method, operation, body)
			if tc.want.Status == "ok" {
				if out.Status != "ok" {
					t.Fatalf("outcome %+v, want ok", out)
				}
			} else {
				connectorExactOutcome(t, tc.name, out, tc.want)
			}
			if operation != "" && operationClaimed(s.root, operation) != tc.claimed {
				t.Fatal("claim state changed", operationClaimed(s.root, operation))
			}
			if native.calls != tc.effects {
				t.Fatal("effects", native.calls)
			}
			if tc.name == "write-claimed-elsewhere" {
				record, ok := ledgerRecord(s.mutations(), "claimed")
				if !ok || record.Pending || !record.Settled || !record.Mutation.Unran() || journal.admits != 0 {
					t.Fatal("claim refusal left no settled record", record)
				}
				again := connectorMutationInvoke(t, s, "computer.workspace.mutation.read", "", read(s, "claimed", "note.md"))
				connectorExactOutcome(t, "read-claimed", again, tc.want)
			}
		})
	}
}

// An attempt whose outcome may have happened is never retried: the same
// operation ID through any mutation method is refused as unknown with no
// second admission, effect or publication, and retirement stays fenced.
func TestConnectorMutationWireUnknownOutcomeIsNeverRetried(t *testing.T) {
	for _, fault := range []string{"admit-after", "save-before", "late-disclosure"} {
		t.Run(fault, func(t *testing.T) {
			s, access, journal, native, _ := connectorMutationFixture(t)
			switch fault {
			case "admit-after":
				journal.admitFault = "after"
			case "save-before":
				journal.saveFault = "before"
			case "late-disclosure":
				native.after = func() { access.clock.now = access.clock.now.Add(16 * time.Second) }
			}
			in := connectorWireWrite(t, s)
			first := connectorMutationInvoke(t, s, "computer.workspace.write", "uncertain", in)
			if fault == "save-before" {
				// The effect is known but its publication is not: memory only.
				if result := connectorWireResult(t, first); result.Publication != "memory_only" || result.Phase != "completed" {
					t.Fatal("uncertain publication promoted", result.Publication, result.Phase)
				}
			} else {
				connectorExactOutcome(t, "first", first, envelope.Outcome{
					Status: "unknown",
					Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
				})
			}
			journal.admitFault, journal.saveFault, native.after = "", "", nil
			admits, saves, calls := journal.admits, journal.saves, native.calls
			edit := wire.ComputerConnectorEdit{
				Execution:      in.Execution,
				CallId:         "edit",
				WorkspaceId:    "work",
				RelativePath:   "note.md",
				ExpectedSHA256: strings.Repeat("a", 64),
				Edits: []wire.ComputerTextEdit{{
					OldText: "new",
					NewText: "next",
				}},
			}
			remove := wire.ComputerConnectorRemove{
				Execution:      in.Execution,
				CallId:         "remove",
				WorkspaceId:    "work",
				RelativePath:   "note.md",
				ExpectedSHA256: strings.Repeat("a", 64),
			}
			for _, retry := range []struct {
				method string
				body   any
			}{{"computer.workspace.write", in}, {"computer.workspace.edit", edit}, {"computer.workspace.remove", remove}} {
				connectorExactOutcome(t, retry.method, connectorMutationInvoke(t, s, retry.method, "uncertain", retry.body), envelope.Outcome{
					Status: "unknown",
					Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
				})
			}
			if journal.admits != admits || journal.saves != saves || native.calls != calls || ledgerSize(s.mutations()) != 1 {
				t.Fatal("unknown outcome was retried", journal.admits, journal.saves, native.calls)
			}
			if record, _ := ledgerRecord(s.mutations(), "uncertain"); record.Settled || record.Pending || s.mutations().freezeForRetirement() == nil {
				t.Fatal("unknown outcome settled or retired", record.Settled, record.Pending)
			}
		})
	}
}

// Capture the real attempt at admission. Refusing it leaves it without an
// engine and spends no claim on the root whose read we are testing.
type refusingLedger struct {
	repoport.Ledger[*writecap.Attempt]
	attempt *writecap.Attempt
}

func (l *refusingLedger) AdmitOperation(_ context.Context, a repoport.LedgerAdmission[*writecap.Attempt]) (ledger.Refusal, error) {
	l.attempt = a.Attempt
	return ledger.Frozen, nil
}

// refusingRecords is an own ledger whose edit view is the refusing one.
type refusingRecords struct {
	repoport.ConnectorLedger
	ledger *refusingLedger
}

func (r refusingRecords) Mutations() (repoport.Ledger[*writecap.Attempt], error) {
	return r.ledger, nil
}

func unranMutation(t *testing.T, s *computerConnector, path string) *writecap.Attempt {
	t.Helper()
	l := new(refusingLedger)
	deps, _, _ := chatMutationDependencies()
	writes := writecap.New(writecap.Deps{Writer: computerfixture.Writer(func() writecap.Writer {
		return writecap.Writer{
			Records: refusingRecords{ledger: l},
			Joined:  true,
		}
	})})
	c := mutationsvc.New(mutationsvc.Deps{
		Writes:   writes,
		Identity: computerfixture.Connector(func() clientport.ConnectorIdentity { return clientport.ConnectorIdentity{} }),
		Digester: computerfixture.Digester(func() clientport.MutationDigester { return deps.Digester }),
		Clock:    computerfixture.Clock(s.root.publicationClock),
		Engine:   computerfixture.Engine(func() capabilityport.MutationEngine { return mutationcap.New(mutationcap.Deps{}) }),
	})
	slot := s.SlotPort(connectorSlotHandle(t, s))
	_, err := mutationsvc.For(c, slot).MutateWorkspace(context.Background(), mutationsvc.MutateWorkspaceCommand{
		OperationID: "capture",
		CallID:      "call",
		Request: mutationsvc.ConnectorCommand{
			WorkspaceID: "work",
			Operation: mutation.Write{
				RelativePath: path,
				Content:      "new",
			},
		},
	})
	if err == nil || l.attempt == nil || !l.attempt.Unran() || l.attempt.Workspace() != "work" || l.attempt.Path() != path {
		t.Fatal("missing refused mutation", err)
	}
	return l.attempt
}
