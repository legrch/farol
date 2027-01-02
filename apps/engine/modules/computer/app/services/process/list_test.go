package process

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestListAndControlCheckConnectionAndCurrentApproval(t *testing.T) {
	h, _, pipe := liveFull(t)
	other := *h.slot
	other.Connection = "another"
	on := For(h.c, &other, nil)
	out, err := on.ListProcesses(t.Context())
	if err != nil || len(out.Jobs) != 0 {
		t.Fatal(out, err)
	}
	if _, err := on.SendInput(t.Context(), SendInputCommand{
		OperationID:      "operation",
		Handle:           pipe.Handle(),
		InputOperationID: "input",
		Text:             "private",
	}); err == nil || pipe.writes != 0 {
		t.Fatal("foreign input")
	}
	cancel := CancelProcessCommand{
		OperationID:       "operation",
		Handle:            pipe.Handle(),
		CancelOperationID: "stop",
	}
	if _, err := on.CancelProcess(t.Context(), cancel); err == nil || pipe.Cancels != 0 {
		t.Fatal("foreign stop")
	}
	other.Connection = h.slot.ConnectionID()
	out, err = on.ListProcesses(t.Context())
	if err != nil || len(out.Jobs) != 1 || out.Jobs[0].Handle != pipe.Handle() || out.Jobs[0].State != process.Running {
		t.Fatal(out, err)
	}
	if _, err := on.CancelProcess(t.Context(), cancel); err != nil || pipe.Cancels != 1 {
		t.Fatal("reconnected stop", err)
	}
	h.owned.Lease.A.Commands = authority.WorkspaceCommands
	if out, err := on.ListProcesses(t.Context()); err == nil || out != nil {
		t.Fatal("disclosed after withdrawal")
	}
}
