package process

import (
	"errors"
	"testing"
)

func TestFixtureRoundTripsAttemptState(t *testing.T) {
	done := make(chan struct{})
	f := Fixture{Generation: 4, Publication: "digest", CollectionDone: done, CollectionErr: errors.New("x"), Cancelling: true}
	p := f.Attempt()
	if got := Inspect(p); got.Generation != 4 || got.Publication != "digest" || got.CollectionDone != done || !got.Cancelling || got.CollectionErr == nil {
		t.Fatal("fixture state lost", got)
	}
	Edit(p, func(f *Fixture) { f.Cancelling, f.Publication = false, "" })
	if p.cancelling || p.execution.Publication != "" || p.collectionDone != done || p.Generation() != 4 {
		t.Fatal("edit changed more than its fields")
	}
	if p.auditOnce == nil || p.auditLock == nil || (Fixture{}).Attempt().collectionDone != nil {
		t.Fatal("fixture attempt locks or channels differ from the fixture")
	}
}
