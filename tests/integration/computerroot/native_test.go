//go:build darwin || linux

package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/role"
	"golang.org/x/sys/unix"
)

const nativeOwner, nativeComputerID, nativeWorkspaceID = "owner", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000004"

// nativeProfile is a new profile for the native root of one gated test.
func nativeProfile(t *testing.T) profile.Binding {
	t.Helper()
	role.Native(t)
	root := role.Directory(t)
	for _, name := range []string{"computer", "computer/mutations", "chat", "task", "workspace"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var stat unix.Stat_t
	if err := unix.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	return profile.Binding{ProfileID: "00000000-0000-4000-8000-000000000001", Root: root, Device: uint64(stat.Dev), Inode: stat.Ino}
}

// nativeComputer is a root whose Access Store, mutation journal, stage owner and
// writer are the real ones over a qualified profile.
type nativeComputer struct {
	profile   profile.Binding
	ingress   *ComputerIngress
	mutations *SettingsMutationIngress
	release   func() error
}

// openNativeComputer composes the root over the profile at binding, whose Store
// it creates or opens. The end of the test closes it.
func openNativeComputer(t *testing.T, binding profile.Binding, mode, generation string) *nativeComputer {
	t.Helper()
	var closers []func() error
	c := &nativeComputer{profile: binding, release: sync.OnceValue(func() error {
		var failed error
		for i := len(closers) - 1; i >= 0; i-- {
			failed = errors.Join(failed, closers[i]())
		}
		return failed
	})}
	t.Cleanup(func() { c.close(t) })
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	qualified, err := profile.Qualify(binding)
	check(err)
	closers = append(closers, qualified.Close)
	computer, _, err := qualified.Roots()
	check(err)
	store, err := accessrepo.OpenMode(ctx, mode, computer.Path, accessrepo.Binding{ProfileID: binding.ProfileID, OwnerID: nativeOwner, ComputerID: nativeComputerID}, accessrepo.Clock{})
	check(err)
	closers = append(closers, store.Close)
	journal, err := mutationrepo.New(ctx, mutationrepo.Root{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID})
	check(err)
	closers = append(closers, journal.Close)
	files, err := filesystem.NewPolicies(binding.Root, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode))
	check(err)
	c.ingress = withClaims(&ComputerIngress{store: store, native: files, peer: wire.Context{ProfileId: binding.ProfileID, BackendGeneration: generation}, ownerID: nativeOwner, computerID: nativeComputerID})
	c.mutations, err = settingsMutationIngress(c.ingress, computerMutationDependencies{Repository: journal, Native: files, Digester: filesystem.Digester{}})
	check(err)
	c.ingress.mutations = c.mutations.Owner
	stage, err := stageinfra.New(qualified)
	check(err)
	baseline := journal.StagingBaseline(ctx, mutationrepo.SettledSelection{OwnerID: nativeOwner, ProfileID: binding.ProfileID, ComputerID: nativeComputerID})
	_, err = c.mutations.selftest.Configure(ctx, selftestsvc.ConfigureCommand{Baseline: baseline, Owner: stage, Lifetime: ctx})
	check(err)
	closers = append(closers, c.mutations.JoinSelfTest, stage.Close, c.mutations.StopSelfTest)
	return c
}

// close releases the root once, in the order of the runtime's own close.
func (c *nativeComputer) close(t *testing.T) {
	t.Helper()
	if err := c.release(); err != nil {
		t.Error(err)
	}
}

// approve publishes the owner's write access to the profile's one workspace.
func (c *nativeComputer) approve(t *testing.T) (string, wire.ComputerAuthorityPublication) {
	t.Helper()
	workspace := filepath.Join(c.profile.Root, "workspace")
	var stat unix.Stat_t
	if err := unix.Lstat(workspace, &stat); err != nil {
		t.Fatal(err)
	}
	fence, err := c.ingress.Deactivate(context.Background(), "deactivate-1")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"ownerId": nativeOwner, "computerId": nativeComputerID, "generation": 1,
		"workspaces":    []any{map[string]any{"workspaceId": nativeWorkspaceID, "root": workspace, "access": "write", "rootIdentity": map[string]string{"device": fmt.Sprint(stat.Dev), "inode": fmt.Sprint(stat.Ino)}}},
		"excludedPaths": []any{}, "capabilities": []string{"workspace.list", "workspace.read", "workspace.write"}, "network": "none", "commands": "none", "expiresAt": time.Now().Add(time.Hour).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	published, err := c.ingress.publisher().Publish(context.Background(), "publish-1", wire.ComputerAuthorityPublishRequest{Fence: fence.Fence, ExpectedStoreRevision: fence.StoreRevision, SettingsRevision: "1", Approval: raw})
	if err != nil {
		t.Fatal(err)
	}
	return workspace, *published
}
