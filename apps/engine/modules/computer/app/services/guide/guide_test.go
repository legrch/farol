package guide

import (
	"context"
	"testing"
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

func (f *fixture) PreviousRuntime() string { return "old" }
