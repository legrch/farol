package claude

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestFollowJoinsAndWaitsForProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.signal = make(chan struct{})
		f.proof = make(chan time.Time)
		done := make(chan error, 1)
		go func() { done <- f.service.FollowClaude(t.Context(), FollowClaudeCommand{}) }()
		synctest.Wait()
		if f.state().Phase != claude.Ready {
			t.Fatal(f.state())
		}
		f.fail = "settle"
		f.approval.Generation++
		previous := f.signal
		f.signal = make(chan struct{})
		close(previous)
		synctest.Wait()
		if f.state().Code != claude.CodeStartUnknown {
			t.Fatal(f.state())
		}
		f.fail = ""
		if f.proofWait != 30*time.Second {
			t.Fatal(f.proofWait)
		}
		f.proof <- time.Now()
		synctest.Wait()
		if f.opens != 2 || f.closes != 2 || f.state().Phase != claude.Ready {
			t.Fatal(f.state())
		}
		f.doc = document.New()
		previous = f.signal
		f.signal = make(chan struct{})
		close(previous)
		synctest.Wait()
		if f.pointer != nil || f.state().Phase != claude.Off {
			t.Fatal(f.state())
		}
		if err := f.service.StopClaude(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestFollowNeverReplaysFailedLaunch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.fail = "prepare"
		f.signal = make(chan struct{})
		if err := f.service.FollowClaude(t.Context(), FollowClaudeCommand{Background: true}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		previous := f.signal
		f.signal = make(chan struct{})
		close(previous)
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if f.opens != 1 || f.state().Code != claude.CodeStartFailed {
			t.Fatal(f.state(), f.opens)
		}
		if err := f.service.StopClaude(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestFollowPublicationWithdrawal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		p := &published{signal: make(chan struct{})}
		f.service.deps.Publication = p
		if err := f.service.FollowClaude(t.Context(), FollowClaudeCommand{Background: true}); err != nil {
			t.Fatal(err)
		}
		defer f.service.StopClaude(t.Context())
		synctest.Wait()
		notify := func() {
			previous := p.signal
			p.signal = make(chan struct{})
			close(previous)
			synctest.Wait()
		}
		p.err = context.Canceled
		notify()
		if f.pointer != nil || f.state().Phase != claude.Off || f.drains != 1 {
			t.Error("withdrawal left a live session", f.state())
		}
		p.err = nil
		p.receipt.Fence = "2"
		notify()
		if f.opens != 2 || f.state().Phase != claude.Ready {
			t.Fatal(f.state(), f.opens)
		}
	})
}
