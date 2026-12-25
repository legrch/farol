package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestShellCheckClaimsUnderTheFenceOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	if out, err := h.v.BeginShell(context.Background(), BeginShellCommand{Run: run}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("shell check without a claim")
	}
	claimed := false
	claim := func() bool {
		if h.l.gate.TryLock() {
			h.l.gate.Unlock()
			t.Fatal("claim outside the ledger gate")
		}
		if claimed {
			return false
		}
		claimed = true
		return true
	}
	call, err := h.v.BeginShell(context.Background(), BeginShellCommand{Run: run, Claim: claim})
	if err != nil || !claimed {
		t.Fatal("shell check refused", err)
	}
	call.End()
	if again, err := h.v.BeginShell(context.Background(), BeginShellCommand{Run: run, Claim: claim}); again != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("claim refused but check admitted")
	}
}

func TestShellCollectionAndSettlement(t *testing.T) {
	h := newHarness(t, context.Background())
	collection := make(chan struct{})
	h.l.records["shell"] = &recordDouble{pending: true, process: &ledger.Process{Collection: collection}}
	if out, _ := h.v.ShellCollection(context.Background(), ShellCollectionQuery{OperationID: "shell"}); out.Done != collection {
		t.Fatal("collection")
	}
	if out, _ := h.v.ShellCollection(context.Background(), ShellCollectionQuery{OperationID: "missing"}); out.Done != nil {
		t.Fatal("collection of a missing record")
	}
	if out, _ := h.v.ShellSettled(context.Background(), ShellSettledQuery{OperationID: "shell"}); out.Settled {
		t.Fatal("pending process settled")
	}
	r := h.l.records["shell"]
	r.pending, r.settled, r.process.Published = false, true, true
	if out, _ := h.v.ShellSettled(context.Background(), ShellSettledQuery{OperationID: "shell"}); !out.Settled {
		t.Fatal("settled process unsettled")
	}
}
