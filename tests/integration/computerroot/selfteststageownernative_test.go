//go:build darwin || linux

package computerroot_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	"github.com/legrch/farol/modules/computer/domain/mutation"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Real retained descriptors on a disposable empty profile. No publication,
// process, installed profile, or live connector is involved.
func TestNativeComputerStageOwnerJoinsOriginalDescriptor(t *testing.T) {
	parent, err := filepath.Abs(filepath.Join("..", "..", "_output", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "stage-owner-native-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			if err := os.RemoveAll(root); err != nil {
				t.Error(err)
			}
		} else {
			t.Log("retained fixture", root)
		}
	})
	for _, name := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var stat unix.Stat_t
	if err := unix.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	q, err := profile.Qualify(profile.Binding{ProfileID: "stage-test", Root: root, Device: uint64(stat.Dev), Inode: stat.Ino})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	o, err := stageinfra.New(q)
	if err != nil {
		t.Fatal(err)
	}
	connector, _, journal, native, _ := connectorProcessFixture(t)
	ledger := connector.mutations()
	stageOperation := "00000000-0000-4000-8000-000000000001"
	ledger.fixture().Put(stageOperation, &settingsMutationOperation{Pending: true, Path: mutation.ScratchPath(stageOperation), Stage: selftestsvc.AttemptFixture{}.Attempt()})
	withStaging(ledger, false, o, context.Background())
	calledBefore := false
	if err := ledger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { calledBefore = true; return nil }, func(err error) error { return err }); err == nil || calledBefore {
		t.Fatal("unknown history admitted")
	}
	withStaging(ledger, true, o, context.Background())
	ledger.fixture().Records()[stageOperation].Path = "wrong"
	if err := ledger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { calledBefore = true; return nil }, func(err error) error { return err }); err == nil || calledBefore {
		t.Fatal("crossed scratch path admitted")
	}
	ledger.fixture().Records()[stageOperation].Path = mutation.ScratchPath(stageOperation)
	ledger.fixture().Put("old-process", &settingsMutationOperation{Pending: true, Process: processsvc.Fixture{}.Attempt()})
	if err := ledger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { calledBefore = true; return nil }, func(err error) error { return err }); err == nil || calledBefore {
		t.Fatal("pending process admitted")
	}
	ledger.fixture().Delete("old-process")
	ledger.fixture().Put("old-scratch", &settingsMutationOperation{Settled: false, Stage: selftestsvc.AttemptFixture{}.Attempt()})
	if err := ledger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { calledBefore = true; return nil }, func(err error) error { return err }); err == nil || calledBefore {
		t.Fatal("unconfirmed scratch admitted another stage")
	}
	ledger.fixture().Delete("old-scratch")
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	finishEntered, finishRelease := make(chan struct{}), make(chan struct{})
	go func() {
		returned <- ledger.withSelfTestStage(context.Background(), stageOperation, func(_ context.Context, fd int, selected port.Root) error {
			var actual unix.Stat_t
			if err := unix.Fstat(fd, &actual); err != nil {
				return err
			}
			flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
			if err != nil || flags&unix.FD_CLOEXEC == 0 {
				return profile.Fail(profile.Refused)
			}
			if strconv.FormatUint(uint64(actual.Dev), 10) != selected.Device || strconv.FormatUint(actual.Ino, 10) != selected.Inode {
				return profile.Fail(profile.Refused)
			}
			close(entered)
			<-release
			return nil
		}, func(err error) error { close(finishEntered); <-finishRelease; return err })
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("attempt did not enter")
	}
	ledger.fixture().Gate().Lock()
	recovery := string(ledger.fixture().Disposition(false))
	ledger.fixture().Gate().Unlock()
	if recovery != "pending_operation" {
		t.Fatal("recovery ignored active staging", recovery)
	}
	if started, err := connector.startProcess(context.Background(), connectorSlotHandle(t, connector), "racing-operation", "racing-call", native.selectLaunch); err == nil || started != nil || journal.selections != 0 || journal.reserves != 0 || native.selects != 0 || native.spawns != 0 {
		t.Fatal("process raced past staging gate", err)
	}
	calledConcurrent := false
	if err := o.Run(context.Background(), func(context.Context, int, port.Root) error { calledConcurrent = true; return nil }); err == nil || calledConcurrent {
		t.Fatal("concurrent attempt admitted")
	}
	ledger.closeSelfTestStageAdmission()
	calledAfterClose := false
	if err := ledger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { calledAfterClose = true; return nil }, func(err error) error { return err }); err == nil || calledAfterClose {
		t.Fatal("closing ledger admitted stage")
	}
	closed := make(chan error, 1)
	go func() { closed <- o.Close() }()
	closedAgain := make(chan error, 1)
	go func() { closedAgain <- o.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for !stageinfra.FixtureClosing(o) {
		if time.Now().After(deadline) {
			t.Fatal("close did not begin")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-closed:
		t.Fatal("closed before callback returned", err)
	default:
	}
	close(release)
	select {
	case <-finishEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("finalization did not begin")
	}
	waited := make(chan struct{})
	go func() { ledger.waitSelfTestStage(); close(waited) }()
	select {
	case <-waited:
		t.Fatal("terminal persistence was not joined")
	default:
	}
	close(finishRelease)
	if err := <-returned; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if err := <-closedAgain; err != nil {
		t.Fatal(err)
	}
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("stage join did not finish")
	}
	called := false
	if err := o.Run(context.Background(), func(context.Context, int, port.Root) error { called = true; return nil }); err == nil || called {
		t.Fatal("closed owner admitted attempt")
	}
	cancelOwner, err := stageinfra.New(q)
	if err != nil {
		t.Fatal(err)
	}
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	cancelLedger := withStagingLedger(true, cancelOwner, lifetime, map[string]*settingsMutationOperation{stageOperation: {Pending: true, Path: mutation.ScratchPath(stageOperation), Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	cancelEntered, cancelResult := make(chan struct{}), make(chan error, 1)
	go func() {
		cancelResult <- cancelLedger.withSelfTestStage(context.Background(), stageOperation, func(ctx context.Context, _ int, _ port.Root) error {
			close(cancelEntered)
			<-ctx.Done()
			return ctx.Err()
		}, func(err error) error { return err })
	}()
	select {
	case <-cancelEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("cancellable callback did not start")
	}
	cancelLifetime()
	select {
	case err := <-cancelResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("runtime cancellation lost", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runtime cancellation did not reach callback")
	}
	replayed := false
	if err := cancelLedger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { replayed = true; return nil }, func(err error) error { return err }); err == nil || replayed {
		t.Fatal("original stage attempt replayed")
	}
	cancelLedger.closeSelfTestStageAdmission()
	if err := cancelOwner.Close(); err != nil {
		t.Fatal(err)
	}
	cancelLedger.waitSelfTestStage()
	replayOwner, err := stageinfra.New(q)
	if err != nil {
		t.Fatal(err)
	}
	replayLedger := withStagingLedger(true, replayOwner, context.Background(), map[string]*settingsMutationOperation{stageOperation: {Pending: true, Path: mutation.ScratchPath(stageOperation), Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	if err := replayLedger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { return nil }, func(err error) error { return err }); err != nil {
		t.Fatal(err)
	}
	replayed = false
	if err := replayLedger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { replayed = true; return nil }, func(err error) error { return err }); err == nil || replayed {
		t.Fatal("completed stage attempt replayed")
	}
	if err := replayOwner.Close(); err != nil {
		t.Fatal(err)
	}
}
