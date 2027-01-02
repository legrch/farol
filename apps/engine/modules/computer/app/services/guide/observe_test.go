package guide

import (
	"context"
	"testing"
)

func TestUnknownIDAndStoppedNotice(t *testing.T) {
	for _, owner := range []bool{false, true} {
		f := setup(t)
		old := f.d.At(runtimePath)
		got, _ := f.ObserveGuide(context.Background(), ObserveGuideCommand{"forgotten"})
		if got.State != "unknown" || len(f.calls) != 0 {
			t.Fatal(got)
		}
		f.fail, f.status = "start", "refused"
		f.ask()
		if a := f.wait(t); a.State != "done" || !a.LeftStopped || a.Reconnected {
			t.Fatal(a, f.calls)
		}
		if owner {
			f.stops++
		} else {
			f.d = f.d.With(runtimePath, old)
		}
		if f.wait(t).LeftStopped {
			t.Fatal("still stopped")
		}
		f.d = f.d.With(runtimePath, nil)
		if f.wait(t).LeftStopped {
			t.Fatal("notice revived")
		}
	}
}
