package folder

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

// A launch is told all that the withdrawal found, and only what is settled as
// settled.
func TestALaunchIsToldWhatTheWithdrawalFound(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.linked["/farol-folders/c"] = true
	facts := rules.Facts{Closed: true}
	launches := Launches{Folders: s, Facts: func() rules.Facts { return facts }}
	for _, want := range []connector.LaunchWithdrawal{
		{Status: connector.RecordRefused, Code: rules.CodeAuthority, Drifts: []rules.Drift{rules.Unmeasured}, Vanished: 2},
		{Status: connector.RecordDone, Settled: true, Drifts: []rules.Drift{rules.Unmeasured}, Vanished: 2, Withdrawn: true},
	} {
		if got := launches.Withdraw(context.Background()); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		facts.Closed = false
	}
}

func TestAdmissionsReadCurrentFactsBeforeTheSlot(t *testing.T) {
	seen := false
	ask := Admissions(func() host.Facts { seen = true; return host.Facts{Closed: true} }, func() bool { return seen })
	if seen || ask() != (rules.Facts{Closed: true, Connecting: true}) {
		t.Fatal("stale admissions")
	}
}
