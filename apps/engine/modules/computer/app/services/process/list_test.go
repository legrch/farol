package process

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestListAndControlCheckConnectionAndCurrentApproval(t *testing.T) {
	h, p, pipe := liveFull(t)
	other := *h.slot
	other.connection = "another"
	on := For(h.c, &other, nil)
	out, err := on.List(t.Context(), ListQuery{})
	if err != nil || len(out.Jobs) != 0 {
		t.Fatal(out, err)
	}
	if _, err := on.Input(t.Context(), InputCommand{OperationID: "operation", Handle: p.handle, InputOperationID: "input", Text: "private"}); err == nil || pipe.writes != 0 {
		t.Fatal("foreign input")
	}
	cancel := CancelCommand{OperationID: "operation", Handle: p.handle, CancelOperationID: "stop"}
	if _, err := on.Cancel(t.Context(), cancel); err == nil || pipe.cancels != 0 {
		t.Fatal("foreign stop")
	}
	other.connection = h.slot.ConnectionID()
	out, err = on.List(t.Context(), ListQuery{})
	if err != nil || len(out.Jobs) != 1 || out.Jobs[0].Handle != p.handle || out.Jobs[0].State != processdomain.Running {
		t.Fatal(out, err)
	}
	if _, err := on.Cancel(t.Context(), cancel); err != nil || pipe.cancels != 1 {
		t.Fatal("reconnected stop", err)
	}
	h.owned.lease.a.Commands = authority.WorkspaceCommands
	if out, err := on.List(t.Context(), ListQuery{}); err == nil || out != nil {
		t.Fatal("disclosed after withdrawal")
	}
}
