package guide

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func TestConsentAndRepeatedID(t *testing.T) {
	f := setup(t)
	f.req.Generation++
	if f.ask() != "changed" || len(f.calls) > 0 || f.ask() != "refused" {
		t.Fatal(f.calls)
	}
}

func TestOnlyAConfirmedOwnerStopReleasesALostStop(t *testing.T) {
	f := setup(t)
	f.fail, f.status = "stop", "unknown"
	f.ask()
	if a := f.wait(t); a.State != "unknown" || a.Step != "stop" {
		t.Fatal(a)
	}
	f.req.OperationID = "second"
	f.stops++
	if f.ask() != "unknown" || len(f.calls) != 1 {
		t.Fatal(f.calls)
	}
	f.confirmed = f.stops
	f.req.OperationID = "third"
	if f.ask() != "running" {
		t.Fatal("confirmed stop held")
	}
	if _, err := f.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
}

func TestUnsettledAdmission(t *testing.T) {
	for _, missing := range []bool{false, true} {
		f := setup(t)
		saved := f.d
		f.d = f.d.With("setup.connect.outcomeUnknown", true)
		if missing {
			f.d = nil
		}
		if f.ask() != "unknown" || len(f.calls) != 0 {
			t.Fatal(missing, f.calls)
		}
		f.d = saved
		f.req.OperationID = "fresh"
		if f.ask() != "running" || f.wait(t).State != "done" {
			t.Fatal(f.calls)
		}
	}
}

func TestOnlyAnAdmittedAdditionConsumesThePick(t *testing.T) {
	f := setup(t)
	f.req.Access, f.req.Commands, f.req.FilePolicy = "", "", ""
	f.added = true
	list := f.d.List("computer.workspaces")
	list[1] = list[1].(*document.Object).With("gitHistoryApproved", true)
	f.d = f.d.With(runtimePath, nil).With("computer.workspaces", list).With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1")
	f.ask()
	if a := f.wait(t); a.State != "done" || !f.added || slices.Contains(f.calls, "git") {
		t.Fatal(a, f.calls)
	}
	f.req.OperationID, f.req.Continues = "invalid", "other"
	if f.ask() != "refused" || !f.added {
		t.Fatal("invalid continuation")
	}
	f.req.OperationID, f.req.Continues = "stale", "addition"
	f.req.BuildID = "other"
	if f.ask() != "changed" || !f.added {
		t.Fatal("spent before admission")
	}
	f.req.OperationID, f.req.BuildID = "valid", "build"
	f.ask()
	if a := f.wait(t); a.State != "done" || f.added || !slices.Contains(f.calls, "git") {
		t.Fatal(a, f.calls)
	}
	// Without its addition the folder is only checked.
	f.d = f.d.With("computer.workspaces", list)
	f.req.Generation = f.d.Count("computer.generation")
	f.req.OperationID, f.calls = "again", nil
	f.ask()
	if a := f.wait(t); a.State != "done" || !slices.Contains(f.calls, "verify") || slices.Contains(f.calls, "git") {
		t.Fatal(a, f.calls)
	}
}

func TestOnlyAContinuationReturnsAnEarlierConnection(t *testing.T) {
	for _, kind := range []string{"addition", "removal"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			f.withResume(t)
			f.req.Access, f.req.Commands, f.req.FilePolicy = "", "", ""
			f.fail, f.status = "verify", "refused"
			f.ask()
			if a := f.wait(t); a.State != "failed" || !a.LeftStopped {
				t.Fatal(a)
			}
			f.fail = ""
			for _, id := range []string{"second", "third"} {
				f.req.OperationID = id
				before := len(f.calls)
				f.ask()
				if a := f.wait(t); a.State != "done" || !a.LeftStopped || a.Reconnected || !slices.Contains(f.calls[before:], "verify") || slices.Contains(f.calls, "start") {
					t.Fatal(a, f.calls)
				}
			}
			// One that found no connection takes over none that the check ended.
			f.added = true
			f.req.OperationID, f.req.Continues = "offline", kind
			f.ask()
			if a := f.wait(t); a.State != "done" || !a.LeftStopped || a.Reconnected || slices.Contains(f.calls, "start") {
				t.Fatal(a, f.calls)
			}
			// The acknowledged command ended a live connector before its follow-up.
			f.returning.Ended(true)
			f.added = true
			f.req.OperationID, f.req.Continues, f.req.PreviousRuntime = "follow", kind, "old"
			f.ask()
			if a := f.wait(t); a.State != "done" || a.LeftStopped || !a.Reconnected || f.deps.Resume.OwesGuide() {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestDisconnectBeforeLostStopCannotReleaseIt(t *testing.T) {
	f := setup(t)
	f.fail, f.status = "stop", "unknown"
	f.before = func(step access.Step) {
		if step.Kind == "stop" {
			f.stops++
			f.confirmed = f.stops
		}
	}
	f.ask()
	if a := f.wait(t); a.State != "unknown" || a.Step != "stop" {
		t.Fatal(a)
	}
	f.req.OperationID = "earlier"
	if f.ask() != "unknown" || f.wait(t).Step != "stop" || len(f.calls) != 1 {
		t.Fatal(f.calls)
	}
	f.stops++
	f.confirmed = f.stops
	f.req.OperationID = "later"
	if f.ask() != "running" || f.wait(t).State != "done" {
		t.Fatal(f.calls)
	}
}
