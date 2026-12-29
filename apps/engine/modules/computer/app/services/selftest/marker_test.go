package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestMarkerLivePermitNeverComesFromRestoredMarker(t *testing.T) {
	h := newHarness(t, context.Background())
	marker, _ := mutation.RestoreSelfTestMarker(testBinding(1), mutation.SelfTestMarkerSelected)
	store := &durableStore{marker: marker}
	x := h.execution(t, nil, passing, nil, 0)
	if x.AdmitMarker(context.Background(), store) || x.HasLiveMarker() || store.markerAdmissions != 1 {
		t.Fatal("restored marker granted a permit")
	}
	if x.AdmitMarker(context.Background(), store) || store.markerAdmissions != 1 {
		t.Fatal("unknown marker retried")
	}
	if h.parent() != "operation_unknown" {
		t.Fatal("unconfirmed marker not fenced", h.parent())
	}
}

func TestMarkerAdmittedPublishesOnePermitAndReleasesTheParent(t *testing.T) {
	h := newHarness(t, context.Background())
	store := &durableStore{}
	x := h.execution(t, nil, passing, nil, 0)
	if !x.AdmitMarker(context.Background(), store) || !x.HasLiveMarker() || store.markerAdmissions != 1 || h.parent() != "settled" {
		t.Fatal("marker not admitted", h.parent())
	}
	if x.AdmitMarker(context.Background(), store) || store.markerAdmissions != 1 {
		t.Fatal("marker admitted twice")
	}
	var missing *Execution
	if missing.AdmitMarker(context.Background(), store) || missing.HasLiveMarker() {
		t.Fatal("missing execution admitted a marker")
	}
}

func TestMarkerPostWriteRefusalDoesNotPublishPermit(t *testing.T) {
	h := newHarness(t, context.Background())
	store := &durableStore{}
	calls := 0
	x := h.execution(t, nil, func(context.Context) error {
		calls++
		if calls > 1 {
			return errors.New("slot changed")
		}
		return nil
	}, nil, 0)
	if x.AdmitMarker(context.Background(), store) || x.HasLiveMarker() || store.markerAdmissions != 1 {
		t.Fatal("unconfirmed marker granted a permit")
	}
	if x.AdmitMarker(context.Background(), store) || store.markerAdmissions != 1 {
		t.Fatal("unconfirmed marker repeated")
	}
}

func TestMarkerShutdownJoinsOriginalWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		store := &blockingStore{durableStore: &durableStore{}, entered: make(chan struct{}), release: make(chan struct{})}
		x := h.execution(t, nil, func(ctx context.Context) error { return ctx.Err() }, nil, 0)
		result := make(chan bool, 1)
		go func() { result <- x.AdmitMarker(context.Background(), store) }()
		<-store.entered
		h.stopParent()
		joined := make(chan struct{})
		go func() { h.waitParent(); close(joined) }()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("shutdown passed in-flight marker")
		default:
		}
		close(store.release)
		if <-result || x.HasLiveMarker() {
			t.Fatal("cancelled write granted permit")
		}
		<-joined
		if h.parent() != "operation_unknown" {
			t.Fatal("lost marker not fenced")
		}
	})
}
