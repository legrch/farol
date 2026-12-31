package connection

import (
	"context"
	"errors"
	"testing"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

const stop = "computer.connector.stop"

func TestAStopAnswersWhatCameOfIt(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	answers(t, call(t, methods, stop, "bare", `{"kind":"owner"}`), `{"status":"done",`+shownState+`}`)
	for i, kind := range []string{"quit", "renewed"} {
		call(t, methods, stop, kind, `{"kind":"`+kind+`"}`)
		if owner.calls[i+1] != (connectioncap.StopCommand{By: connectiondomain.Stopper(kind)}) {
			t.Fatal(owner.calls)
		}
	}
	call(t, methods, stop, "flow", `{"kind":"owner","resume":true}`)
	if owner.calls[len(owner.calls)-1] != (connectioncap.StopCommand{By: connectiondomain.Change}) {
		t.Fatal(owner.calls)
	}
}

func TestOnlyAnOwnersStopIsTheFolderFlows(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for _, kind := range []string{"quit", "renewed"} {
		got := call(t, methods, stop, kind, `{"kind":"`+kind+`","resume":true}`)
		if got.Status != "refused" || got.Code != "invalid_ingress_request" || len(owner.calls) != 0 {
			t.Fatal(kind, got, owner.calls)
		}
	}
}

// A deadline that is over still halts, and the state is read outside it.
func TestADeadlineThatIsOverStillHalts(t *testing.T) {
	owner := &recorder{}
	answers(t, call(t, served(t, owner), stop, "operation", `{"kind":"quit","deadlineMillis":"1"}`), `{"status":"done",`+shownState+`}`)
	if len(owner.calls) != 1 || !errors.Is(owner.over, context.DeadlineExceeded) || owner.until.UnixMilli() != 1 || owner.reads != 1 {
		t.Fatal(owner.calls, owner.over, owner.until, owner.reads)
	}
}

// The largest deadline of the wire is a far one, not a past one.
func TestTheLargestDeadlineIsNotOver(t *testing.T) {
	owner := &recorder{}
	call(t, served(t, owner), stop, "operation", `{"kind":"owner","deadlineMillis":"18446744073709551615"}`)
	if len(owner.calls) != 1 || owner.over != nil || owner.until.IsZero() {
		t.Fatal(owner.calls, owner.over, owner.until)
	}
}
