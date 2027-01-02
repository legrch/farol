package claude

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestReconcileOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.barrier = "open"
		go f.reconcile()
		synctest.Wait()
		go f.reconcile()
		synctest.Wait()
		if f.opens != 1 || f.state().Phase != claude.Starting {
			t.Fatal("started competing sessions")
		}
		close(f.release)
		synctest.Wait()
		f.reconcile()
		if f.opens != 1 || f.writes != 1 || f.admitted != 1 || f.pointer == nil || f.pointer.Generation != 2 || f.state().Phase != claude.Ready || !f.state().Commands {
			t.Fatal("the same choice needs exactly one ready session", f.state())
		}
	})
}

func TestReconcileFailure(t *testing.T) {
	for _, step := range []string{"digest", "full", "prepare", "publish", "rename", "unknown"} {
		t.Run(step, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := setup(t)
				f.fail = step
				f.reconcile()
				code := claude.CodeStartFailed
				if step == "rename" || step == "unknown" {
					code = claude.CodeStartUnknown
				}
				if f.pointer != nil || f.opens != 1 || f.closes != 1 || f.state().Code != code || f.state().Phase != claude.Unavailable {
					t.Fatal("failed launch escaped settlement", f.state(), f.opens, f.closes)
				}
				if step == "digest" || step == "full" || step == "prepare" || step == "unknown" {
					if f.writes != 0 || f.admitted != 0 {
						t.Fatal("published before preparation")
					}
				} else if f.writes != 1 || f.confirms != 1 {
					t.Fatal("missing publication or stop proof")
				}
			})
		})
	}
}

func TestOffDuringStart(t *testing.T) {
	for _, at := range []string{"revision", "open", "load", "prepare", "admit", "publish"} {
		t.Run(at, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := setup(t)
				f.barrier = at
				go f.reconcile()
				synctest.Wait()
				if f.state().Phase != claude.Starting {
					t.Fatal("missed the barrier")
				}
				f.doc = document.New()
				go f.reconcile()
				synctest.Wait()
				if f.state().Phase != claude.Stopping {
					t.Fatal("off waited behind a dependency")
				}
				close(f.release)
				synctest.Wait()
				if f.state().Phase != claude.Off || f.closes != f.opens || f.pointer != nil {
					t.Fatal("retained a withdrawn session", f.state())
				}
				if at != "publish" && f.writes != 0 || at == "revision" && f.opens != 0 {
					t.Fatal("continued an obsolete start")
				}
			})
		})
	}
}

func TestUncertainSessionKeepsOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		f.fail = "settle"
		f.approval.Generation++
		f.reconcile()
		if f.opens != 1 || f.closes != 1 || f.state().Code != claude.CodeStartUnknown {
			t.Fatal("lost the unsettled session", f.state())
		}
		f.fail = ""
		f.reconcile()
		if f.opens != 2 || f.closes != 2 || f.confirms != 1 || f.begins != 1 || f.state().Phase != claude.Ready {
			t.Fatal("replacement did not wait for settlement", f.state())
		}
	})
}

func TestLaunchCanRefuseShell(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.fail = "shell"
		f.reconcile()
		if state := f.state(); state.Phase != claude.Ready || state.Commands || f.pointer == nil {
			t.Fatal("displayed commands beyond the launch", state)
		}
	})
}

func TestSettingsChangeDuringPrepare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.barrier = "prepare"
		go f.reconcile()
		synctest.Wait()
		f.doc = document.New()
		close(f.release)
		synctest.Wait()
		if f.writes != 0 || f.admitted != 0 || f.closes != 1 || f.state().Phase != claude.Off {
			t.Fatal("published after Settings withdrew approval", f.state())
		}
	})
}

func TestUncertainPointerKeepsOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		f.fail = "hide"
		f.approval.Generation++
		f.reconcile()
		if f.pointer == nil || f.opens != 1 || f.closes != 1 || f.state().Code != claude.CodeStartUnknown {
			t.Fatal("opened before proving pointer retirement", f.state())
		}
		first := *f.pointer
		f.fail = ""
		f.reconcile()
		if f.opens != 2 || f.closes != 1 || f.drains != 1 || f.pointer == nil || first.RuntimeID == f.pointer.RuntimeID {
			t.Fatal("repeated settlement or failed to replace the launch")
		}
	})
}

func TestChoiceGenerationEndsSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		f.approval.ExpiresAt = f.approval.ExpiresAt.Add(time.Hour)
		f.reconcile()
		if f.opens != 1 || f.closes != 0 {
			t.Fatal("expiry renewal replaced the session")
		}
		f.doc = f.doc.With("connectors.claude.generation", float64(4))
		f.reconcile()
		if f.opens != 2 || f.closes != 1 || f.drains != 1 {
			t.Fatal(f.opens, f.closes, f.drains)
		}
	})
}

func TestFailureSurvivesWithheldApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.fail = "prepare"
		f.signal = make(chan struct{})
		if err := f.service.Follow(t.Context(), FollowCommand{Background: true}); err != nil {
			t.Fatal(err)
		}
		defer f.service.Stop(t.Context(), StopCommand{})
		synctest.Wait()
		wake := func() {
			old := f.signal
			f.signal = make(chan struct{})
			close(old)
			synctest.Wait()
		}
		saved := f.approval
		f.approval.Generation = 0
		wake()
		if f.state().Code != claude.CodeStartFailed {
			t.Error("pause erased the failure", f.state())
		}
		f.approval = saved
		f.fail = ""
		wake()
		if f.opens != 1 || f.state().Code != claude.CodeStartFailed {
			t.Error("refused change repeated a start", f.opens)
		}
		f.doc = f.doc.With("connectors.claude.generation", float64(3)).With("connectors.claude.enabled", false)
		wake()
		if f.state().Phase != claude.Off {
			t.Error(f.state())
		}
		f.doc = f.doc.With("connectors.claude.generation", float64(4)).With("connectors.claude.enabled", true)
		wake()
		if f.opens != 2 || f.state().Phase != claude.Ready {
			t.Fatal(f.opens, f.state())
		}
	})
}

func TestFailedStartRechecksPublication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.barrier = "prepare"
		f.fail = "prepare"
		go f.reconcile()
		synctest.Wait()
		f.service.deps.Publication = published{err: context.Canceled}
		close(f.release)
		synctest.Wait()
		if f.state().Phase != claude.Off || f.closes != 1 {
			t.Fatal(f.state())
		}
	})
}

func TestNewReceiptWithSameChoiceReplacesSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.reconcile()
		p := published{}
		p.receipt.Fence = "2"
		f.service.deps.Publication = p
		f.reconcile()
		if f.opens != 2 || f.closes != 1 || f.drains != 1 || f.state().Phase != claude.Ready {
			t.Fatal(f.opens, f.closes, f.drains, f.state())
		}
	})
}
