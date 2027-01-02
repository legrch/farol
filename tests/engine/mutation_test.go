//go:build darwin || linux

package engine

import (
	"os"
	"path/filepath"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// mutated is the durable answer of one connector mutation in this phase.
func mutated(t *testing.T, outcome wire.Outcome, phase string) wire.ComputerConnectorMutationResponse {
	t.Helper()
	if outcome.Status != "ok" {
		t.Fatalf("the mutation answered %s %s", outcome.Status, value(outcome.Code))
	}
	response := data[wire.ComputerConnectorMutationResponse](t, "ComputerConnectorMutationResponse", outcome)
	if response.Phase != phase || response.Publication != "durable" {
		t.Fatalf("a %s mutation: %s", phase, outcome.Data)
	}
	return response
}

// journal is how many mutations the profile's one journal retains.
func (fx *fixture) journal(t *testing.T) int {
	t.Helper()
	records, err := os.ReadDir(filepath.Join(fx.profile, "computer", "mutations"))
	must(t, err)
	return len(records)
}

// A created and an edited file keep their receipts over a new connector session
// of the same run. A repeated operation is not run again, and access the owner
// withdrew neither writes nor discloses a receipt.
func TestNativeConnectorMutationNormalRuntimeSocketAndReconnect(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	target := filepath.Join(fx.workspace, "note.md")
	const created, edited = "one old fragment\n", "one new fragment\n"
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	write := wire.ComputerConnectorWrite{
		Execution:    c.opened.Execution,
		CallId:       "create",
		WorkspaceId:  c.folder,
		RelativePath: "note.md",
		Content:      created,
	}
	first := mutated(t, c.call("computer.workspace.write", write, "native-create"), "completed")
	if first.Origin.Binding != c.opened.Endpoint.Binding || first.Receipt.BeforeSHA256 != nil {
		t.Fatalf("the created file's receipt: %+v", first)
	}
	mutated(t, c.call("computer.workspace.write", write, "native-collision"), "failed")
	conflict := mutated(t, c.call("computer.workspace.edit", c.edit("note.md", digest("another content"), "old", "new"), "native-conflict"), "failed")
	if conflict.Failure == nil || conflict.Failure.Code != "WORKSPACE_MUTATION_CONFLICT" {
		t.Fatalf("an edit over another content: %+v", conflict.Failure)
	}
	second := mutated(t, c.call("computer.workspace.edit", c.edit("note.md", first.Receipt.AfterSHA256, "old", "new"), "native-edit"), "completed")
	content(t, target, edited)
	if value(second.Receipt.BeforeSHA256) != first.Receipt.AfterSHA256 {
		t.Fatalf("the edit's receipt: %+v", second.Receipt)
	}
	e.close(c, "first-close")

	next := e.reconnect()
	retained := mutated(t, next.receipt("native-edit", "note.md"), "completed")
	if retained.Origin != second.Origin || retained.Execution != next.opened.Execution || retained.Origin.Execution == retained.Execution ||
		retained.Receipt.AfterSHA256 != second.Receipt.AfterSHA256 {
		t.Fatalf("the receipt over a new session: %+v, was %+v", retained, second)
	}
	write.Execution, write.CallId = next.opened.Execution, "duplicate"
	if repeated := next.call("computer.workspace.write", write, "native-create"); repeated.Status != "unknown" {
		t.Fatalf("the repeated operation answered %s %s", repeated.Status, value(repeated.Code))
	}

	// The change waits for the MCP process, which still asks.
	watching := next.start("computer.member.observe", wire.Empty{}, "")
	taking := e.start("computer.authority.change", fx.takeAway(), "withdraw")
	if seen := next.outcome(watching); seen.Status != "ok" {
		t.Fatalf("the MCP process's watch: %s %s", seen.Status, value(seen.Code))
	}
	write.CallId = "withdrawn"
	next.refused("computer.workspace.write", write, "withdrawn")
	if read := next.receipt("native-edit", "note.md"); read.Status == "ok" {
		t.Fatalf("a withdrawn session read a receipt: %s", read.Data)
	}
	next.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	if made := e.changed(e.outcome(taking)); made.Status != "done" {
		t.Fatalf("the change: %s %s", made.Status, value(made.Code))
	}
	content(t, target, edited)
	// The create, the collision, the conflict and the edit: nothing else was
	// admitted, and all four share the one journal.
	if kept := fx.journal(t); kept != 4 {
		t.Fatalf("the journal holds %d mutations", kept)
	}
	e.end(t)
}

// A removed file keeps its receipt, and reading that receipt removes nothing: a
// file put in its place and its neighbor stay.
func TestNativeConnectorRemoveRetainsOriginalAndPreservesReplacement(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	target, neighbor := filepath.Join(fx.workspace, "owned.md"), filepath.Join(fx.workspace, "neighbor.md")
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	c := e.connect()
	created := mutated(t, c.call("computer.workspace.write", wire.ComputerConnectorWrite{
		Execution:    c.opened.Execution,
		CallId:       "create",
		WorkspaceId:  c.folder,
		RelativePath: "owned.md",
		Content:      "owned",
	}, "create-owned"), "completed")
	must(t, os.WriteFile(neighbor, []byte("keep"), 0600))
	removed := mutated(t, c.call("computer.workspace.remove", wire.ComputerConnectorRemove{
		Execution:      c.opened.Execution,
		CallId:         "remove",
		WorkspaceId:    c.folder,
		RelativePath:   "owned.md",
		ExpectedSHA256: created.Receipt.AfterSHA256,
	}, "remove-owned"), "completed")
	if removed.RemoveReceipt == nil || removed.RemoveReceipt.BeforeSHA256 != created.Receipt.AfterSHA256 || removed.Receipt != nil {
		t.Fatalf("the removal's receipt: %+v", removed)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("the file is still there:", err)
	}
	must(t, os.WriteFile(target, []byte("replacement"), 0600))
	observed := mutated(t, c.receipt("remove-owned", "owned.md"), "completed")
	if observed.RemoveReceipt == nil || *observed.RemoveReceipt != *removed.RemoveReceipt {
		t.Fatalf("the removal's receipt changed: %+v", observed.RemoveReceipt)
	}
	content(t, target, "replacement")
	content(t, neighbor, "keep")
	e.close(c, "close")
	e.stop(t)
}
