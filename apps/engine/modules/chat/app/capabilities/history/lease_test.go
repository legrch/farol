package history

import (
	"context"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestCapabilityWithCurrentRefusesUnusableLease(t *testing.T) {
	scope := capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}
	a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	invalid := func(err error) {
		t.Helper()
		if err == nil || err.Error() != "chat_history_authority_invalid" {
			t.Fatal("unusable lease was honoured", err)
		}
	}
	var nilLease *lease
	invalid(nilLease.WithCurrent(context.Background(), func(capabilityport.HistoryReadScope) error { t.Fatal("inspect ran"); return nil }))
	invalid((&lease{}).WithCurrent(context.Background(), func(capabilityport.HistoryReadScope) error { t.Fatal("inspect ran"); return nil }))
	invalid(l.WithCurrent(context.Background(), nil))
}

// Qualification brackets the inspection: it runs once before and once after
// the callback, and the callback's own error is returned unchanged without a
// second qualification.
func TestCapabilityQualifiesAroundInspection(t *testing.T) {
	scope := capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}
	var order []string
	a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error { order = append(order, "qualify"); return nil }))
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	order = nil
	if err := l.WithCurrent(context.Background(), func(capabilityport.HistoryReadScope) error { order = append(order, "inspect"); return nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"qualify", "inspect", "qualify"}) {
		t.Fatal("qualification did not bracket inspection", order)
	}
	order = nil
	boom := errors.New("inspect failed")
	if err := l.WithCurrent(context.Background(), func(capabilityport.HistoryReadScope) error { order = append(order, "inspect"); return boom }); !errors.Is(err, boom) {
		t.Fatal("inspect error was replaced", err)
	}
	if !reflect.DeepEqual(order, []string{"qualify", "inspect"}) {
		t.Fatal("failed inspection qualified again", order)
	}
}

// A qualification failure before the inspection keeps the callback from
// running; one after it withholds the result with the qualification error.
