package mutation

import (
	"context"
	"errors"
	"testing"
)

func TestConnectorObservationCallbackMustSettleOnce(t *testing.T) {
	for _, stage := range []int{1, 2} {
		for _, mode := range []string{"zero", "double", "swallowed", "late-error"} {
			t.Run(map[int]string{1: "preflight", 2: "final"}[stage]+"/"+mode, func(t *testing.T) {
				f := newConnectorFixture(t)
				f.store.record = connectorCompletedRecord(t, f)
				guard := f.current(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				guard.hook = func(call int, inspect func() error) error {
					if call != stage {
						return inspect()
					}
					switch mode {
					case "zero":
						return nil
					case "double":
						_ = inspect()
						_ = inspect()
						return nil
					case "swallowed":
						cancel()
						_ = inspect()
						return nil
					case "late-error":
						_ = inspect()
						return errors.New("unsettled current read guard")
					}
					return nil
				}
				observer, err := NewConnectorObserver(f.selection.ConnectorOwner, f.store, guard)
				if err != nil {
					t.Fatal(err)
				}
				out, err := observer.Observe(ctx, ConnectorObservation{"work", "note.md"})
				if out != nil {
					t.Fatal("unsettled guard disclosed metadata")
				}
				want := "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
				if mode == "swallowed" {
					want = "WORKSPACE_MUTATION_CANCELLED"
				}
				requireCode(t, err, want)
				if guard.calls != stage || f.store.loads != stage-1 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
					t.Fatal("invalid current callback had effects")
				}
			})
		}
	}
	// Swallow the final inspect's classified rejection without cancellation.
	f := newConnectorFixture(t)
	guard := f.current(t)
	guard.hook = func(_ int, inspect func() error) error { _ = inspect(); return nil }
	observer, err := NewConnectorObserver(f.selection.ConnectorOwner, f.store, guard)
	if err != nil {
		t.Fatal(err)
	}
	out, err := observer.Observe(context.Background(), ConnectorObservation{"work", "note.md"})
	if out != nil {
		t.Fatal("swallowed missing-record rejection disclosed")
	}
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_NOT_FOUND")
	if guard.calls != 2 || f.store.loads != 1 || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatal("swallowed inspect error caused effects")
	}
}
