package lifetime

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestLifetimeCancelEndsOnlyItsOwnContext(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	lifetime := NewLifetime(parent)
	owned := lifetime.Context()
	if owned.Err() != nil || lifetime.Closed() {
		t.Fatal("new lifetime already ended", owned.Err())
	}
	if err := lifetime.Cancel(); err != nil || owned.Err() == nil || parent.Err() != nil || lifetime.Closed() {
		t.Fatal("cancel", err, owned.Err(), parent.Err(), lifetime.Closed())
	}
	ended := NewLifetime(parent)
	cancel()
	if ended.Context().Err() == nil {
		t.Fatal("lifetime outlived its parent context")
	}
}

func TestZeroLifetimeClosesAndCancelsNothing(t *testing.T) {
	var lifetime Lifetime
	if lifetime.Context() == nil || lifetime.Context().Err() != nil {
		t.Fatal("zero lifetime context", lifetime.Context())
	}
	if err := lifetime.Cancel(); err != nil || lifetime.Context().Err() != nil {
		t.Fatal("zero lifetime cancelled something", err)
	}
	if err := lifetime.Close(); err != nil || !lifetime.Closed() {
		t.Fatal("zero lifetime close", err)
	}
}

// Every step runs in order although earlier ones fail, the lifetime is closed
// before the first one, and the failures join in step order.
func TestLifetimeCloseRunsEveryStepOnceAndJoinsItsFailures(t *testing.T) {
	var lifetime Lifetime
	first, third := errors.New("first"), errors.New("third")
	var ran []string
	step := func(name string, err error) Step {
		return func() error {
			if !lifetime.Closed() {
				t.Error(name, "ran before the lifetime was closed")
			}
			ran = append(ran, name)
			return err
		}
	}
	got := lifetime.Close(step("first", first), step("second", nil), step("third", third), step("fourth", nil))
	if !slices.Equal(ran, []string{"first", "second", "third", "fourth"}) {
		t.Fatal("steps", ran)
	}
	if got == nil || got.Error() != "first\nthird" || !errors.Is(got, first) || !errors.Is(got, third) {
		t.Fatal("joined failures", got)
	}
	if again := lifetime.Close(step("late", errors.New("late"))); again != got || len(ran) != 4 {
		t.Fatal("close ran again", again, ran)
	}
}

func TestLifetimeConcurrentCloseWaitsForTheOneRun(t *testing.T) {
	var lifetime Lifetime
	entered, release := make(chan struct{}), make(chan struct{})
	failure := errors.New("release unconfirmed")
	runs := 0
	step := func() error {
		runs++
		close(entered)
		<-release
		return failure
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- lifetime.Close(step) }()
	<-entered
	go func() { second <- lifetime.Close(step) }()
	select {
	case err := <-second:
		t.Fatal("concurrent close did not wait", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	a, b := <-first, <-second
	if a != b || !errors.Is(a, failure) || runs != 1 {
		t.Fatal("concurrent close", a, b, runs)
	}
}

func TestOwnedReleasesOnlyABuiltOwner(t *testing.T) {
	type resource struct {
		released int
	}
	failure := errors.New("release")
	release := func(r *resource) error { r.released++; return failure }
	var absent *resource
	if err := Owned(absent, release)(); err != nil {
		t.Fatal("released an owner that was never built", err)
	}
	built := &resource{}
	step := Owned(built, release)
	if built.released != 0 {
		t.Fatal("building the step released the owner")
	}
	if err := step(); err != failure || built.released != 1 {
		t.Fatal("release", err, built.released)
	}
}
