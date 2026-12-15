package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
)

type wrappedTransport struct{ port.ConnectorTransport }

func TestFixtureReadsAndSetsStateWithoutTheAdmission(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.service)
	if f.Current() != nil || f.Closed() != nil || f.Retained() != nil || f.RecentOpens() != 0 || f.ClosedDigest() != "" || f.ClosedParent() != "" {
		t.Fatal("fresh fixture")
	}
	if cancel, done := f.Renewal(); cancel != nil || done != nil {
		t.Fatal("renewal without a slot")
	}
	slot := h.open("first")
	h.admission.Hold()
	defer h.admission.Release()
	if f.Current() != slot {
		t.Fatal("current")
	}
	f.MarkClosing(true)
	f.MarkStartupUncertain()
	f.SetStatusCheck("expected", "acknowledged")
	if !slot.Closing() || !slot.StartupUncertain() || slot.ExpectedStatusCheckID() != "expected" || slot.StatusCheckID() != "acknowledged" {
		t.Fatal("marks")
	}
	f.MarkClosing(false)
	f.WrapTransport(func(inner port.ConnectorTransport) port.ConnectorTransport { return wrappedTransport{inner} })
	if wrapped, ok := slot.Transport().(wrappedTransport); !ok || wrapped.ConnectorTransport != h.transport {
		t.Fatal("wrap")
	}
	copy := f.CopyCurrent()
	if copy == slot || copy.Attachment() != slot.Attachment() {
		t.Fatal("copy")
	}
	if previous := f.ReplaceCurrent(copy); previous != slot || f.Current() != copy {
		t.Fatal("replace")
	}
	f.ReplaceCurrent(slot)
	f.SetClosedParent("parent")
	if f.ClosedParent() != "parent" {
		t.Fatal("parent")
	}
}

func TestFixtureCloseSlotNeverRetains(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if err := FixtureOf(h.service).CloseSlot(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if FixtureOf(h.service).Current() != nil || FixtureOf(h.service).Retained() != nil {
		t.Fatal("fixture close kept the slot or its participant")
	}
	requireCalls(t, withoutRenewal(h.calls.take()), "guard close", "detach first", "transport close", "owner withdraw")
}

func TestFixtureHoldPanicsOnSecondRelease(t *testing.T) {
	h := newHarness(t)
	release, err := FixtureOf(h.service).Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	requirePanic(t, "second release", release)
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("a refused release left the admission again", enters, leaves)
	}
}

func TestFixtureHoldRefusesAnEndedContext(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.service)
	var nilCtx context.Context
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"nil": nilCtx, "cancelled": cancelled} {
		if release, err := f.Hold(ctx); !errors.Is(err, errUnavailable) || release != nil {
			t.Fatal(name, "context was not refused with the Service's refusal", err)
		}
	}
	release, err := f.Hold(context.Background())
	if err != nil {
		t.Fatal("a refused hold took the admission", err)
	}
	release()
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("a refused hold entered the admission", enters, leaves)
	}
}

func TestFixtureHoldExcludesTheAdmission(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.service)
	release, err := f.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	waiting, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if _, err := f.Hold(waiting); !errors.Is(err, errUnavailable) {
		t.Fatal("a second hold passed the held admission", err)
	}
	release()
	again, err := f.Hold(context.Background())
	if err != nil {
		t.Fatal("the admission was not freed by the release", err)
	}
	again()
}

func requirePanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal(name, "did not panic")
		}
	}()
	f()
}

func withoutRenewal(calls []string) []string {
	var out []string
	for _, call := range calls {
		if call != "renewal joined" {
			out = append(out, call)
		}
	}
	return out
}
