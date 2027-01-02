package history

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Close through a copied handle waits for an active inspection on the shared
// gate; once it wins, no handle, earlier lease or waiting admission runs the
// qualifier or an inspection again, while the lifetime is still live.
func TestCapabilityCloseWaitsForInspectionAndThenRefusesEverything(t *testing.T) {
	gate := &watchedGate{attempts: make(chan struct{}, 16)}
	var qualifications int
	a, err := New(context.Background(), capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}, gate, profileRoot(func() error {
		qualifications++
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	gate.attempted(t, "admission")
	copied := *a
	inside, release, inspected := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		inspected <- l.WithCurrent(context.Background(), func(capabilityport.HistoryReadScope) error {
			close(inside)
			<-release
			return nil
		})
	}()
	<-inside
	gate.attempted(t, "inspection")
	closed := make(chan struct{})
	go func() { copied.Close(); close(closed) }()
	gate.attempted(t, "Close")
	admitted := make(chan capabilityport.HistoryReadLease, 1)
	go func() {
		waiting, err := a.AdmitHistoryRead(context.Background())
		if err != nil {
			waiting = nil
		}
		admitted <- waiting
	}()
	gate.attempted(t, "waiting admission")
	select {
	case <-closed:
		t.Fatal("Close completed while an inspection held the gate")
	default:
	}
	close(release)
	if err := <-inspected; err != nil {
		t.Fatal("the inspection that held the gate lost its result", err)
	}
	<-closed
	waiting := <-admitted
	after := qualifications
	ran := false
	inspect := func(capabilityport.HistoryReadScope) error { ran = true; return nil }
	leases := []capabilityport.HistoryReadLease{l}
	if waiting != nil {
		leases = append(leases, waiting)
	}
	for _, lease := range leases {
		if err := lease.WithCurrent(context.Background(), inspect); err == nil {
			t.Fatal("a lease stayed usable after Close")
		}
	}
	for _, h := range []*Capability{a, &copied} {
		if _, err := h.AdmitHistoryRead(context.Background()); err == nil {
			t.Fatal("a handle admitted a read after Close")
		}
	}
	if ran || qualifications != after {
		t.Fatal("qualification or inspection ran after Close won", ran, qualifications-after)
	}
}
