package container

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/exchange"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// NativeLaunch is the trusted launch these fixtures hand to composition.
type NativeLaunch = launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]

// Shared wire invocation for CPU and native retirement tests. Native fixtures
// retain their Darwin build constraints and explicit native-lane admission.
func retirementCall(t *testing.T, runtime *container, name string, body any) *envelope.Outcome {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	methods, err := invocation.Open(bind.Chat(bind.ChatServices{Retirement: runtime.chat().retirement}))
	if err != nil {
		t.Fatal(err)
	}
	method := methods[name]
	result, err := method.Handle(context.Background(), envelope.Request{OperationID: "effect-" + name, Body: raw})
	if err != nil || result == nil {
		t.Fatal(result, err)
	}
	return result
}

// Actual native stores and filesystem. The old owner is closed without a clean
// handoff, with a real prepared/unknown journal record but no workspace effect.
// This does not establish process death, arbitrary descendant closure, Electron
// selection or permission to replay any old operation.
func recoveryNativeFixture(t *testing.T) (NativeLaunch, string, mutation.Binding) {
	t.Helper()
	launch, old := retirementStorageFixtureAs(t, true, true, "owner", false, func(*NativeLaunch) {})
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "note.md"), []byte("retained native recovery text\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "untouched.txt"), []byte("unrequested recovery canary\n"), 0600); err != nil {
		t.Fatal(err)
	}
	nativeSettingsPublication(t, old, workspace, 1)
	binding := mutation.Binding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: "unknown-write", OwnerID: launch.OwnerID, ProfileID: launch.Profile.ProfileID, ComputerID: launch.ComputerID}, ComputerGeneration: 1, WorkspaceID: "00000000-0000-4000-8000-000000000004", RelativePath: "note.md", RequestDigest: strings.Repeat("a", 64)}
	prepared, err := mutation.NewPrepared(binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = old.computer().mutationStore.Admit(context.Background(), prepared); err != nil {
		t.Fatal(err)
	}
	uncertain, err := prepared.Refuse(mutation.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"})
	if err != nil {
		t.Fatal(err)
	}
	if err = old.computer().mutationStore.Save(context.Background(), uncertain); err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	launch.StoreMode = "open"
	launch.SettingsMutations = false
	launch.HostLifetimeID, launch.ChildLaunchID = "recovery-host", "recovery-child"
	return launch, workspace, binding
}

func recoverySnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range []string{"chat", "task", filepath.Join("computer", "mutations"), "workspace"} {
		if name == "workspace" {
			if _, err := os.Lstat(filepath.Join(root, name)); os.IsNotExist(err) {
				out[name] = "absent"
				continue
			} else if err != nil {
				t.Fatal(err)
			}
		}
		err := filepath.WalkDir(filepath.Join(root, name), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && name != "workspace" {
				return nil
			}
			var data []byte
			if entry.Type().IsRegular() {
				data, err = os.ReadFile(path)
				if err != nil {
					return err
				}
			} else if !entry.IsDir() {
				return fmt.Errorf("unexpected non-regular recovery fixture: %s", path)
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			// Reads may update access time; content, identity and change times must stay intact.
			var physical unix.Stat_t
			if err := unix.Lstat(path, &physical); err != nil {
				return err
			}
			out[strings.TrimPrefix(path, root)] = fmt.Sprintf("%o:%d:%d:%d:%d:%d:%d:%v:%v:%s", info.Mode(), physical.Dev, physical.Ino, physical.Uid, physical.Gid, physical.Nlink, physical.Size, physical.Mtim, physical.Ctim, data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// Aggregate port doubles only: real Computer policy/leases and transport run,
// but no native Store, filesystem, Task/Chat journal or normal app is qualified.
type computerClockFixture struct{ now time.Time }

func (c *computerClockFixture) Now() time.Time { return c.now }

func TestStartupChecksOnlyTheOwnersRequiredForThisLaunch(t *testing.T) {
	run := container{profile: new(profile.Qualified), chats: chatOwners{journal: new(chatrepo.Repository), browser: new(exchange.Exchange), results: new(result.Native), lifecycle: new(chatlifecycle.Service), conversations: new(ChatIngress), tabs: new(registry.Service)}, computers: computerOwners{store: new(accessrepo.Store), ingress: new(ComputerIngress), connector: new(Connector)}}
	if err := run.required(NativeLaunch{}); err != nil {
		t.Fatal(err)
	}
	for name, launch := range map[string]NativeLaunch{
		"settings writer": {StateDirectory: "/state"},
		"fresh session":   {StartupMode: "fresh"},
		"selected read":   {CodexRead: new(tasklaunch.Read)},
		"mutation owner":  {SettingsMutations: true},
	} {
		if err := run.required(launch); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatal(name, err)
		}
	}
	run.computer().connector = nil
	if err := run.required(NativeLaunch{}); err == nil || !strings.Contains(err.Error(), "connector") {
		t.Fatal(err)
	}
}

// BuildID matches the development build used by the host and its test peers.
const BuildID = "development"

var ingressNative = flag.Bool("ingress-native", false, "Run the Lead-owned disposable normal CLI composition journey")

// Real disposable native stores and boot composition; terminal facts are explicit
// fixtures here. Actual child close/recorder is covered by the TS host integration.
func retirementStorageFixture(t *testing.T, mutations bool) (NativeLaunch, *container) {
	return retirementStorageFixtureAs(t, mutations, false, "owner", false, func(*NativeLaunch) {})
}

// retirementStorageFixtureAs changes the launch before its runtime is built.
func retirementStorageFixtureAs(t *testing.T, mutations, desktopLayout bool, ownerID string, retain bool, change func(*NativeLaunch), desktopName ...string) (NativeLaunch, *container) {
	t.Helper()
	if !*ingressNative {
		t.Skip("Requires exclusive native lane and -ingress-native")
	}
	parent := filepath.Join("..", "..", "..", "..", "_output", "tmp")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "retirement-boot-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	cleanupRoot := root
	t.Cleanup(func() {
		if !retain && !t.Failed() {
			if err := os.RemoveAll(cleanupRoot); err != nil {
				t.Error(err)
			}
		}
	})
	if desktopLayout {
		name := "Farol Dev"
		if len(desktopName) == 1 {
			name = desktopName[0]
		}
		root = filepath.Join(root, name, "farol-state", "go-core")
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if mutations {
		if err := os.Mkdir(filepath.Join(root, "computer", "mutations"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	launch := NativeLaunch{Profile: profile.Binding{ProfileID: "retirement-profile", Root: root, Device: uint64(st.Dev), Inode: st.Ino}, OwnerID: ownerID, ComputerID: "computer", Home: root, StoreMode: "create", HostLifetimeID: "host-1", ChildLaunchID: "child-1"}
	launch.SettingsMutations = mutations
	if mutations {
		launch.Profile.ProfileID = "00000000-0000-4000-8000-000000000001"
		launch.ComputerID = "00000000-0000-4000-8000-000000000002"
		if desktopLayout {
			launch.Profile.ProfileID = freshEmptyRecoveryFixtureUUID(t)
			launch.ComputerID = freshEmptyRecoveryFixtureUUID(t)
		}
	}
	change(&launch)
	runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID, Tunnel())
	if err != nil {
		t.Fatal(err)
	}
	if mutations {
		withDeliveryStore(t, runtime, &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}})
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	return launch, runtime
}

// heldDescriptors identifies every open descriptor by number and file.
func heldDescriptors() map[[3]uint64]bool {
	held := map[[3]uint64]bool{}
	var st unix.Stat_t
	for fd := 0; fd < 1024; fd++ {
		if unix.Fstat(fd, &st) == nil {
			held[[3]uint64{uint64(fd), uint64(st.Dev), st.Ino}] = true
		}
	}
	return held
}

// newDescriptors lists the numbers open now that before did not hold. A count
// would also move when the finalizer closes a file an earlier test dropped.
func newDescriptors(before map[[3]uint64]bool) (fds []uint64) {
	for held := range heldDescriptors() {
		if !before[held] {
			fds = append(fds, held[0])
		}
	}
	return fds
}

// emptyProfileLaunch is a first-provisioning launch with Settings mutations
// over a never-used profile beside the seed's own.
func emptyProfileLaunch(t *testing.T, seed NativeLaunch) NativeLaunch {
	t.Helper()
	root, err := os.MkdirTemp(filepath.Dir(seed.Profile.Root), "retirement-empty-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			_ = os.RemoveAll(root)
		}
	})
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"computer", "chat", "task", filepath.Join("computer", "mutations")} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	launch := seed
	launch.Profile.ProfileID, launch.ComputerID = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	launch.Profile.Root, launch.Home, launch.Profile.Device, launch.Profile.Inode = root, root, uint64(st.Dev), st.Ino
	launch.SettingsMutations = true
	return launch
}

// startTraceSeed warms the process once, so later descriptor counts compare
// only what one composition owns.
func startTraceSeed(t *testing.T) NativeLaunch {
	t.Helper()
	seed, warm := retirementStorageFixture(t, true)
	if err := warm.Close(); err != nil {
		t.Fatal(err)
	}
	return seed
}

// statefulLaunch gives a launch its state directory, so that the runtime serves
// the settings document.
func statefulLaunch(t *testing.T, launch NativeLaunch) NativeLaunch {
	t.Helper()
	directory, err := os.MkdirTemp(filepath.Dir(launch.Profile.Root), "retirement-state-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			_ = os.RemoveAll(directory)
		}
	})
	launch.StateDirectory = directory
	return launch
}

func freshEmptyRecoveryFixtureUUID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
}
