//go:build darwin || linux

package lifecycle

import (
	"errors"
	"strings"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestAStopIsProvenOnlyOnceTheOtherProcessIsGone(t *testing.T) {
	s, repo, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	kill := process(t, root)
	stop(t, s)
	short := time.Millisecond
	if _, err := s.Wait(ctx, WaitCommand{Patience: short}); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	if err := confirm(s, short); !errors.Is(err, domain.ErrMember) {
		t.Fatal("confirmed beside a living member", err)
	}
	if proof, err := s.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
		t.Fatal(proof, err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
	kill()
	if _, err := s.Wait(ctx, WaitCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
	proof, err := s.Proof(ctx, ProofQuery{})
	if err != nil || proof.Proof == nil || proof.Proof.Lifetime == "" || proof.Proof.Stop != 1 || proof.Proof.Preparation != 1 {
		t.Fatal(proof, err)
	}
	entries, err := repo.Entries()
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
			if between && !errors.Is(err, domain.ErrStop) || !between && err != nil {
				t.Fatal(err)
			}
			if !between {
				finish()
			}
			if proof, err := s.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
				t.Fatal("a proof beside a reopened admission", proof, err)
			}
		})
	}
}
