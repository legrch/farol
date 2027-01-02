//go:build darwin || linux

package lifecycle

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestAProofThatCannotGiveTheLockUpConfirmsNothing(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.release = errDisk
	if err := confirm(s, 0); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

// What was asked before a Stop, or of another owner, neither reopens admission
// nor confirms it, and writes nothing.
func TestAnOlderRevisionIsRefusedAndWritesNothing(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	before := current(s)
	stop(t, s)
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
	for _, seen := range []connector.StartRevision{before, {Lifetime: "other", Stop: current(s).Stop}, {}} {
		err := s.Prepare(ctx, capabilityport.LifecyclePrepareParams{
			Digest: b,
			Seen:   seen,
		})
		if !errors.Is(err, domain.ErrLifecycleStopped) || failure.Of(err) != failure.Refused {
			t.Fatal(seen, err)
		}
		if err := s.ConfirmStop(ctx, seen); !errors.Is(err, domain.ErrLifecycleStop) {
			t.Fatal(seen, err)
		}
	}
	if there, err := repo.HasMarker(lifecycle.Prepared(b)); there || err != nil {
		t.Fatal("something was written", err)
	}
	if now := observe(t, s); now.Proof == nil || now.Revision == before {
		t.Fatal("an overtaken call forgot the confirmation", now)
	}
}

func TestANewerStopDuringAProofLeavesItUnconfirmed(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.releasing = func(string) { stop(t, s) }
	if err := confirm(s, 0); !errors.Is(err, domain.ErrLifecycleStop) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

func TestAStopIsProvenOnlyOnceTheOtherProcessIsGone(t *testing.T) {
	s, repo, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	kill := process(t, root)
	stop(t, s)
	short := time.Millisecond
	if err := s.WaitForStop(within(t, short)); !errors.Is(err, domain.ErrLifecycleMember) {
		t.Fatal(err)
	}
	if err := confirm(s, short); !errors.Is(err, domain.ErrLifecycleMember) {
		t.Fatal("confirmed beside a living member", err)
	}
	if proof := observe(t, s).Proof; proof != nil {
		t.Fatal(proof)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
	kill()
	if err := s.WaitForStop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
	proof, err := s.Observe(ctx)
	if err != nil || proof.Proof == nil || proof.Proof.Lifetime == "" || proof.Proof.Stop != 1 || proof.Proof.Preparation != 1 {
		t.Fatal(proof, err)
	}
	entries, err := repo.ListMarkers()
	if err != nil || !strings.Contains(strings.Join(entries, " "), "active-") {
		t.Fatal("the dead member's history is gone", entries, err)
	}
	// Another owner reads the same markers and knows of no proof.
	other, _, _ := at(t, root)
	if got := observe(t, other); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
}

// A preparation that was counted before a confirmation and publishes after it
// reopens the admission that confirmation spoke of.
func TestAPreparationThatPublishesAfterAConfirmationLeavesNoProof(t *testing.T) {
	for name, between := range map[string]bool{
		"after the confirmation":           false,
		"between the proof and its record": true,
	} {
		t.Run(name, func(t *testing.T) {
			s, repo, _ := fixture(t)
			stop(t, s)
			paused, resume, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			repo.locking = func() { close(paused); <-resume }
			go func() { done <- prepare(s, a) }()
			<-paused
			finish := func() {
				close(resume)
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
			if between {
				repo.unlocked = finish
			}
			err := confirm(s, 0)
			if between && !errors.Is(err, domain.ErrLifecycleStop) || !between && err != nil {
				t.Fatal(err)
			}
			if !between {
				finish()
			}
			if proof := observe(t, s).Proof; proof != nil {
				t.Fatal("a proof beside a reopened admission", proof)
			}
		})
	}
}
