//go:build darwin || linux

package container

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"testing"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"

	"github.com/legrch/farol/modules/computer/app/port"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	"golang.org/x/sys/unix"
)

// temporaryParent is the system's shared temporary directory, whatever TMPDIR
// says; the connector makes its roots there.
func temporaryParent() string {
	if goruntime.GOOS == "darwin" {
		return "/private/tmp"
	}
	return "/tmp"
}

// profileFixtureParent is where a fixture whose profile is qualified lives: the
// user's temporary directory on Darwin. On Linux that is the shared sticky /tmp,
// which no profile may have as an ancestor, so it is below the checkout.
func profileFixtureParent(t *testing.T) string {
	t.Helper()
	parent := os.TempDir()
	if goruntime.GOOS == "linux" {
		parent = filepath.Join("..", "..", "_output", "tmp")
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
	}
	absolute, err := filepath.Abs(parent)
	if err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		t.Fatal(err)
	}
	return physical
}

// Real filesystem producer with an injected native lease. This does not prove
// a real profile qualification, journal, Shell, Electron or provider flow.
func TestNativeStagedWorkspaceRetainsGateUntilRelease(t *testing.T) {
	base, err := os.MkdirTemp(temporaryParent(), "farol-stage-workspace-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("retained fixture", base)
			return
		}
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
		}
	})
	stagePath, workspace := filepath.Join(base, "stage"), filepath.Join(base, "workspace")
	for _, path := range []string{stagePath, workspace} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var stageStat, wsStat unix.Stat_t
	if err := unix.Lstat(stagePath, &stageStat); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lstat(workspace, &wsStat); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(stagePath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	root := port.Root{Path: workspace, Device: strconv.FormatUint(uint64(wsStat.Dev), 10), Inode: strconv.FormatUint(wsStat.Ino, 10)}
	id := "00000000-0000-4000-8000-000000000001"
	binding := mutation.ScratchBinding{RunID: id, Root: workspace, Leaf: mutation.ScratchPath(id), RootIdentity: mutation.DirectoryIdentity{Device: root.Device, Inode: root.Inode}, ExpectedInventory: mutation.EmptyScratchInventory}
	ledger := withStagingLedger(true, stageinfra.Fixture{}.Owner(), context.Background(), map[string]*settingsMutationOperation{id: {Workspace: "work", Path: binding.Leaf, Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	w := stagedWorkspaceFor(t, ledger, id, filesystem.NewMutable(base), false)
	request := computerstore.MutationRequest{Workspace: computerstore.MutationDescriptor{WorkspaceID: "work", Root: workspace, ApprovedRoot: root}, Operation: mutation.Scratch{Binding: binding}, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { return publish() }}
	selected, err := w.BeginStage(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	attempt := selected
	selftestsvc.SetStageOwner(selftestsvc.StagedStage(attempt), selftestsvc.StageOwnerFunc(func(ctx context.Context, use func(context.Context, int, port.Root) error) error {
		return use(ctx, fd, port.Root{Path: stagePath, Device: strconv.FormatUint(uint64(stageStat.Dev), 10), Inode: strconv.FormatUint(stageStat.Ino, 10)})
	}))
	result, err := attempt.Execute(context.Background())
	if err != nil || result == nil || !result.Directory.Valid() {
		t.Fatalf("publication: %#v %v", result, err)
	}
	ledger.fixture().Gate().Lock()
	pending := ledger.staging().StagePending()
	ledger.fixture().Gate().Unlock()
	if !pending {
		t.Fatal("gate released before terminal publication")
	}
	if _, err := attempt.Execute(context.Background()); err == nil {
		t.Fatal("native operation repeated")
	}
	attempt.Release()
	ledger.fixture().Gate().Lock()
	pending = ledger.staging().StagePending()
	ledger.fixture().Gate().Unlock()
	if pending {
		t.Fatal("gate not released")
	}
}
