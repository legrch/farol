//go:build darwin || linux

package container

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Actual runtime Close waits for the same test attempt and finalization before
// releasing the qualified profile. The callback has no publication effects.
func TestNativeRuntimeCloseJoinsStageFinalization(t *testing.T) {
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "_output", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "stage-runtime-native-")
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
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "computer", "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	q, err := profile.Qualify(profile.Binding{ProfileID: "stage-runtime", Root: root, Device: uint64(st.Dev), Inode: st.Ino})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stageinfra.New(q)
	if err != nil {
		t.Fatal(err)
	}
	computer, _, err := q.Roots()
	if err != nil {
		t.Fatal(err)
	}
	journal, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &container{lifetime: desktoplifetime.NewLifetime(context.Background()), profile: q, computers: computerOwners{stageOwner: owner, mutationStore: journal, connector: &Connector{}}}
	lifetime := runtime.lifetime.Context()
	stageOperation := "00000000-0000-4000-8000-000000000002"
	ledger := withStagingLedger(true, owner, lifetime, map[string]*settingsMutationOperation{stageOperation: {Pending: true, Path: mutation.ScratchPath(stageOperation), Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	runtime.computer().mutations = ledger.writeOwner
	entered, nativeRelease, finalEntered, finalRelease := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	attempt := make(chan error, 1)
	go func() {
		attempt <- ledger.withSelfTestStage(context.Background(), stageOperation, func(context.Context, int, port.Root) error { close(entered); <-nativeRelease; return nil }, func(err error) error { close(finalEntered); <-finalRelease; return err })
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("native callback did not enter")
	}
	closed := make(chan error, 1)
	go func() { closed <- runtime.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ledger.fixture().Gate().Lock()
		closing := ledger.staging().StageClosed()
		ledger.fixture().Gate().Unlock()
		if closing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("runtime did not close admission")
		}
		time.Sleep(time.Millisecond)
	}
	close(nativeRelease)
	select {
	case <-finalEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("finalization did not enter")
	}
	select {
	case err := <-closed:
		t.Fatal("runtime closed before terminal finalization", err)
	default:
	}
	if _, _, err := q.Roots(); err != nil {
		t.Fatal("profile closed before finalization", err)
	}
	selection := mutationrepo.SettledSelection{OwnerID: "owner", ProfileID: "stage-runtime", ComputerID: "computer"}
	if ok, err := journal.InspectStagingProcesses(context.Background(), selection); err != nil || !ok {
		t.Fatal("journal closed before finalization", err)
	}
	close(finalRelease)
	if err := <-attempt; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runtime close did not return")
	}
	if _, _, err := q.Roots(); err == nil {
		t.Fatal("runtime left profile open")
	}
	if _, err := journal.InspectStagingProcesses(context.Background(), selection); err == nil {
		t.Fatal("runtime left journal open")
	}
}
