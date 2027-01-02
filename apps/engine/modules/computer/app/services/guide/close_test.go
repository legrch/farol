package guide

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
)

func TestCloseJoinsDispatchedStepAndAdmitsNoMore(t *testing.T) {
	f := setup(t)
	entered, release, joined := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.before = func(s access.Step) {
		if s.Kind == "access" {
			close(entered)
			<-release
		}
	}
	f.ask()
	<-entered
	if f.ask() != "refused" {
		t.Fatal("repeated")
	}
	f.req.OperationID = "other"
	if f.ask() != "busy" {
		t.Fatal("not busy")
	}
	withdraw := f.req
	withdraw.OperationID, withdraw.Access, withdraw.Commands, withdraw.FilePolicy = "withdraw", "read", "", ""
	if reply, _ := f.GuideFolder(context.Background(), GuideFolderCommand{Request: withdraw}); reply.State != "busy" || reply.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(reply)
	}
	got, _ := f.ObserveGuide(context.Background(), ObserveGuideCommand{"first"})
	if got.State != "running" || got.Step != "access" {
		t.Fatal(got)
	}
	go func() {
		_ = f.CloseGuide(context.Background(), CloseGuideCommand{})
		close(joined)
	}()
	for {
		f.mu.Lock()
		closing := f.closed
		f.mu.Unlock()
		if closing {
			break
		}
		runtime.Gosched()
	}
	select {
	case <-joined:
		t.Fatal("joined early")
	default:
	}
	close(release)
	<-joined
	if f.ask() != "refused" || len(f.calls) != 2 || f.d.Count("computer.generation") != 2 {
		t.Fatal(f.calls)
	}
}

func TestSealLetsConnectionWithdrawStartBeforeJoin(t *testing.T) {
	f := setup(t)
	started, withdraw := make(chan struct{}), make(chan struct{})
	f.before = func(s access.Step) {
		if s.Kind == "start" {
			close(started)
			<-withdraw
			f.fail, f.status = "start", "refused"
		}
	}
	f.ask()
	<-started
	ctx := context.Background()
	sealed := make(chan struct{})
	go func() {
		_ = f.CloseGuide(ctx, CloseGuideCommand{SealOnly: true})
		close(sealed)
	}()
	select {
	case <-sealed:
	case <-time.After(3 * time.Second):
		close(withdraw)
		t.Fatal("seal waited for start")
	}
	f.req.OperationID = "after"
	if f.ask() != "refused" {
		t.Fatal("sealed guide admitted work")
	}
	close(withdraw)
	_ = f.CloseGuide(ctx, CloseGuideCommand{})
	if f.active != nil || f.results["first"].answer.Reconnected {
		t.Fatal("start not joined")
	}
}
