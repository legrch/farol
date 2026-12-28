package folder

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// A launch is told all that the withdrawal found, and only what is settled as
// settled.
func TestALaunchIsToldWhatTheWithdrawalFound(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.linked["/farol-folders/c"] = true
	facts := Facts{Closed: true}
	launches := Launches{Folders: s, Facts: func() Facts { return facts }}
	for _, want := range []capability.LaunchWithdrawal{
		{Status: Refused, Code: rules.CodeAuthority, Drifts: []rules.Drift{rules.Unmeasured}, Vanished: 2},
		{Status: Done, Settled: true, Drifts: []rules.Drift{rules.Unmeasured}, Vanished: 2, Withdrawn: true},
	} {
		if got := launches.Withdraw(context.Background()); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		facts.Closed = false
	}
}
