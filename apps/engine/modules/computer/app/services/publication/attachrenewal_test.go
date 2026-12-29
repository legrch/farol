package publication

import (
	"context"
	"errors"
	"testing"
)

// Attach replaces the attached renewal; Detach clears only the slot's own.
func TestAttachAndDetachKeepOneRenewal(t *testing.T) {
	h := newHarness(t)
	older, newer := &Renewal{}, &Renewal{}
	var olderRecord, newerRecord *Renewal
	attach := func(r *Renewal, record **Renewal) {
		if _, err := For(h.svc, r).AttachRenewal(context.Background(), AttachRenewalCommand{Attached: func() {
			if !mutexHeld(&h.state) {
				t.Fatal("attached outside R")
			}
			if h.svc.renewal != r {
				t.Fatal("the slot was told before the swap")
			}
			*record = r
		}}); err != nil {
			t.Fatal(err)
		}
	}
	detach := func(record *Renewal) {
		if err := h.svc.detachRenewal(func() *Renewal { return record }); err != nil {
			t.Fatal(err)
		}
	}
	attach(older, &olderRecord)
	if h.svc.renewal != older || olderRecord != older {
		t.Fatal("attach")
	}
	attach(newer, &newerRecord)
	detach(olderRecord)
	if h.svc.renewal != newer {
		t.Fatal("a stale slot detached a newer renewal")
	}
	detach(newerRecord)
	if h.svc.renewal != nil {
		t.Fatal("detach")
	}
	attach(older, &olderRecord)
	attach(nil, &olderRecord)
	if h.svc.renewal != nil || olderRecord != nil {
		t.Fatal("a nil renewal did not detach")
	}
	if err := h.svc.detachRenewal(nil); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
}
