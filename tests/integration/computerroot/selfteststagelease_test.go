package computerroot_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Controlled native callback and in-memory ledger only; not a filesystem,
// process, desktop, or installed-runtime witness.
func TestStageLeaseJoinsNativeBeforeReleaseAndPreventsReplay(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	lifetime, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, releaseRun, runDone := make(chan context.Context, 1), make(chan struct{}), make(chan error, 1)
	ledger := stageLedgerOver(stageOwnerFunc(func(ctx context.Context, _ func(context.Context, int, port.Root) error) error {
		entered <- ctx
		<-releaseRun
		return ctx.Err()
	}), lifetime, map[string]*settingsMutationOperation{id: {Pending: true, Path: mutation.ScratchPath(id), Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	lease, err := ledger.beginSelfTestStage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	go func() { runDone <- lease.Run(func(context.Context, int, port.Root) error { return nil }) }()
	var lent context.Context
	select {
	case lent = <-entered:
	case <-time.After(time.Second):
		t.Fatal("run not entered")
	}
	cancel()
	select {
	case <-lent.Done():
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
	case <-time.After(50 * time.Millisecond):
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
	ledger := stageLedgerOver(stageOwnerFunc(func(context.Context, func(context.Context, int, port.Root) error) error { return nil }), context.Background(), map[string]*settingsMutationOperation{id: {Pending: true, Path: mutation.ScratchPath(id), Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	lease, err := ledger.beginSelfTestStage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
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

// stageLedgerOver is a literal ledger owner holding records whose stage owner
// is owner, with the staging baseline confirmed.
func stageLedgerOver(owner selftestsvc.StageOwner, lifetime context.Context, records map[string]*settingsMutationOperation) *SettingsMutationIngress {
	s := withLedger(&SettingsMutationIngress{}, records)
	selftestsvc.Bind(s.selftest, true, owner, lifetime)
	return s
}

// stageOwnerFunc is a stage owner over one func.
type stageOwnerFunc func(context.Context, func(context.Context, int, port.Root) error) error

// Run calls f.
func (f stageOwnerFunc) Run(ctx context.Context, use func(context.Context, int, port.Root) error) error {
	return f(ctx, use)
}
