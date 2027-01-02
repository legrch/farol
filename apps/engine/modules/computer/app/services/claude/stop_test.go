package claude

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestStopBeforeReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.barrier = "publish"
		go f.reconcile()
		synctest.Wait()
		if f.pointer == nil || f.state().Phase != claude.Starting {
			t.Fatal("publication barrier missed")
		}
		go f.service.Stop(context.Background(), StopCommand{})
		synctest.Wait()
		if f.state().Phase != claude.Stopping || f.begins != 1 || f.drains != 1 {
			t.Fatal("engine stop was hidden")
		}
		close(f.release)
		synctest.Wait()
		f.reconcile()
		if f.state().Phase != claude.Off || f.opens != 1 || f.closes != 1 || f.pointer != nil || f.drains != 1 || f.confirms != 1 {
			t.Fatal("the service reopened after shutdown", f.state())
		}
	})
}

func TestWithdrawOnlyOurLaunch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		other := *f.pointer
		other.RuntimeID = "replacement"
		f.pointer = &other
		if err := f.service.Stop(context.Background(), StopCommand{}); err != nil || f.pointer != &other || f.state().Phase != claude.Off {
			t.Fatal("old stop erased a different pointer", err)
		}
	})
}

func TestLateCommandProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		first := *f.pointer
		saved := f.doc
		f.doc = document.New()
		f.barrier = "drain"
		done := make(chan struct{})
		go func() {
			f.reconcile()
			close(done)
		}()
		synctest.Wait()
		if f.state().Phase != claude.Stopping || f.pointer != nil || f.closes != 1 || f.drains != 1 {
			t.Fatal("a command blocked retirement", f.state())
		}
		f.doc = saved
		go f.reconcile()
		synctest.Wait()
		f.expires <- time.Time{}
		<-done
		synctest.Wait()
		state := f.state()
		if state.Phase != claude.Off || !state.CommandsUnconfirmed || state.Code != claude.CodeCommandStopUnconfirmed || f.opens != 1 || f.drains != 1 {
			t.Fatal("deadline lost the outstanding command", state)
		}
		close(f.release)
		synctest.Wait()
		if f.drains != 1 || f.begins != 1 || f.confirms != 1 || f.opens != 2 || f.pointer == nil || f.pointer.RuntimeID == first.RuntimeID ||
			f.state().Phase != claude.Ready || f.state().CommandsUnconfirmed || f.state().Code != "" {
			t.Fatal("late proof failed to release a fresh session", f.state())
		}
	})
}

func TestNewestChoiceReplacesWaitingStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		f.barrier = "drain"
		f.approval.Generation++
		go f.reconcile()
		synctest.Wait()
		f.approval.Generation++
		go f.reconcile()
		synctest.Wait()
		close(f.release)
		synctest.Wait()
		if f.revisions != 2 || f.opens != 2 || f.closes != 1 || f.request.ComputerGeneration != 6 {
			t.Fatal("opened a superseded choice", f.opens, f.request.ComputerGeneration)
		}
	})
}

func TestStopJoinsCollector(t *testing.T) {
	for _, delay := range []time.Duration{7 * time.Second, 13 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			f := setup(t)
			f.reconcile()
			f.barrier = "drain"
			result := make(chan error, 1)
			go func() { result <- f.service.Stop(t.Context(), StopCommand{}) }()
			synctest.Wait()
			time.Sleep(5 * time.Second)
			f.expires <- time.Now()
			synctest.Wait()
			time.Sleep(delay - 5*time.Second)
			synctest.Wait()
			early := len(result) > 0
			close(f.release)
			err := <-result
			if early || err != nil {
				t.Error(delay, early, err)
			}
			if err := f.service.Stop(t.Context(), StopCommand{}); err != nil || f.closes != 1 || f.drains != 1 {
				t.Fatal(err, f.closes, f.drains)
			}
		})
	}
}

func TestStopReportsFailedClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		f.fail = "settle"
		if err := f.service.Stop(t.Context(), StopCommand{}); err != domain.ErrConnectorStopUnconfirmed {
			t.Error(err)
		}
		f.fail = ""
		if err := f.service.Stop(t.Context(), StopCommand{}); err != nil || f.closes != 2 || f.drains != 1 || f.begins != 1 || f.waits != 1 {
			t.Fatal(err, f.closes, f.drains, f.begins, f.waits)
		}
	})
}

func TestStopCancelsFollowerRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.barrier = "settings"
		if err := f.service.Follow(t.Context(), FollowCommand{Background: true}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		result := make(chan error, 1)
		go func() { result <- f.service.Stop(t.Context(), StopCommand{}) }()
		synctest.Wait()
		if len(result) == 0 {
			t.Error("seal left a settings read waiting")
		}
		close(f.release)
		if err := <-result; err != nil || f.opens != 0 {
			t.Fatal(err, f.opens)
		}
	})
}

func TestStopCancelsReadOfStartingSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.barrier = "open"
		go f.reconcile()
		synctest.Wait()
		opening := f.release
		f.barrier = "settings"
		f.release = make(chan struct{})
		close(opening)
		synctest.Wait()
		result := make(chan error, 1)
		go func() { result <- f.service.Stop(t.Context(), StopCommand{}) }()
		synctest.Wait()
		if len(result) == 0 {
			t.Error("seal left the starting session waiting for settings")
		}
		close(f.release)
		if err := <-result; err != nil || f.closes != 1 || f.pointer != nil {
			t.Fatal(err, f.closes, f.pointer)
		}
	})
}
