package computerroot_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
)

// Controlled native callback and in-memory ledger only; not a filesystem,
// process, desktop, or installed-runtime witness.
func TestStageLeaseJoinsNativeBeforeReleaseAndPreventsReplay(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	lifetime, cancel := context.WithCancel(context.Background())
	defer cancel()
	ledger := withStagingLedger(true, stageinfra.Fixture{}.Owner(), lifetime, map[string]*settingsMutationOperation{id: {Pending: true, Path: mutation.ScratchPath(id), Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	lease, err := ledger.beginSelfTestStage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	entered, releaseRun, runDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	selftestsvc.SetStageOwner(lease, stageOwnerFunc(func(ctx context.Context, _ func(context.Context, int, port.Root) error) error {
		close(entered)
		<-releaseRun
		return ctx.Err()
	}))
	go func() { runDone <- lease.Run(func(context.Context, int, port.Root) error { return nil }) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("run not entered")
	}
	cancel()
	select {
	case <-selftestsvc.StageContext(lease).Done():
	case <-time.After(time.Second):
		t.Fatal("cancellation not delivered")
	}
	released := make(chan struct{})
	go func() { lease.Release(); close(released) }()
	ledger.closeSelfTestStageAdmission()
	waited := make(chan struct{})
	go func() { ledger.waitSelfTestStage(); close(waited) }()
	select {
	case <-released:
		t.Fatal("released during native run")
	case <-waited:
		t.Fatal("wait finished during native run")
	default:
	}
	if _, err := ledger.beginSelfTestStage(context.Background(), id); err == nil {
		t.Fatal("same operation admitted twice")
	}
	close(releaseRun)
	if err := <-runDone; err != context.Canceled {
		t.Fatalf("lost original cancellation: %v", err)
	}
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("release did not join run")
	}
	select {
	case <-waited:
	case <-time.After(time.Second):
		t.Fatal("ledger did not join release")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); lease.Release() }()
	}
	wg.Wait()
	if err := lease.Run(func(context.Context, int, port.Root) error { return nil }); err == nil {
		t.Fatal("released lease ran again")
	}
}

func TestStageLeaseKeepsGateAfterRunUntilTerminalSaveFinishes(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	ledger := withStagingLedger(true, stageinfra.Fixture{}.Owner(), context.Background(), map[string]*settingsMutationOperation{id: {Pending: true, Path: mutation.ScratchPath(id), Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	lease, err := ledger.beginSelfTestStage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	selftestsvc.SetStageOwner(lease, stageOwnerFunc(func(context.Context, func(context.Context, int, port.Root) error) error { return nil }))
	if err := lease.Run(func(context.Context, int, port.Root) error { return nil }); err != nil {
		t.Fatal(err)
	}
	ledger.closeSelfTestStageAdmission()
	waited := make(chan struct{})
	go func() { ledger.waitSelfTestStage(); close(waited) }()
	select {
	case <-waited:
		t.Fatal("gate released before terminal save")
	default:
	}
	lease.Release()
	select {
	case <-waited:
	case <-time.After(time.Second):
		t.Fatal("gate did not close")
	}
}

// stageOwnerFunc is a stage owner over one func.
type stageOwnerFunc func(context.Context, func(context.Context, int, port.Root) error) error

// Run calls f.
func (f stageOwnerFunc) Run(ctx context.Context, use func(context.Context, int, port.Root) error) error {
	return f(ctx, use)
}
