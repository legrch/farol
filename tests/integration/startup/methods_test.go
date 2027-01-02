//go:build unix

package startup_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
)

// The registered native desktop method set of each startup graph. A method that
// is lost, added or silently overwritten while boot composes the runtime changes
// one of these lists. Real private stores in a disposable profile root, with no
// Electron host, provider, browser page or launched child process. The serve
// path adds the Task catalogue, policy and settings methods; those are not
// reachable through the exported runtime and are not claimed here.

// nativeLaunch is the trusted launch the runtime composes.
type nativeLaunch = computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config]

func fixtureID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
}

// launchFixture creates a private profile root under the repository's
// _output/tmp, which the native profile policy accepts, unlike a world-writable
// system temp ancestor.
func launchFixture(t *testing.T, mutations bool) nativeLaunch {
	t.Helper()
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "_output", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "startup-methods-")
	if err != nil {
		t.Fatal(err)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	children := []string{"computer", "chat", "task"}
	if mutations {
		children = append(children, filepath.Join("computer", "mutations"))
	}
	for _, child := range children {
		if err := os.Mkdir(filepath.Join(root, child), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var stat syscall.Stat_t
	if err := syscall.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	return nativeLaunch{
		Profile: profile.Binding{
			ProfileID: fixtureID(t),
			Root:      root,
			Device:    uint64(stat.Dev),
			Inode:     stat.Ino,
		},
		OwnerID:    "owner",
		ComputerID: fixtureID(t),
		Home:       root,
		StoreMode:  "create",
	}
}

// pollingLanes are the lanes of the reads that wait long, in every startup graph.
var pollingLanes = map[string]envelope.Lane{
	"chat.browser.next":               {Name: "browser", Body: "BrowserNext"},
	"computer.settings.document.next": {Name: "settings", Body: "SettingsDocumentNext"},
	"computer.connector.health":       {Name: "health", Body: "ComputerConnectorHealthRequest"},
}

// registeredMethods composes the launch's runtime and returns the sorted names
// of its methods with the lanes they carry after the runtime's own wrapping.
func registeredMethods(t *testing.T, launch nativeLaunch) ([]string, map[string]envelope.Lane) {
	t.Helper()
	client, desktop := container.Tunnel()
	runtime, err := container.NewNativeRuntime(context.Background(), launch, "startup-methods", boot.BuildID, client, desktop)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	names, lanes := make([]string, 0, len(methods)), make(map[string]envelope.Lane)
	for name, method := range methods {
		if method.Handle == nil {
			t.Fatalf("method %s has no handler after the runtime's own wrapping", name)
		}
		names = append(names, name)
		if method.Lane != (envelope.Lane{}) {
			lanes[name] = method.Lane
		}
	}
	slices.Sort(names)
	return names, lanes
}

// stateful gives a launch the state directory the desktop always names, which
// holds the settings document.
func stateful(t *testing.T, launch nativeLaunch) nativeLaunch {
	t.Helper()
	launch.StateDirectory = filepath.Join(launch.Profile.Root, "state")
	if err := os.Mkdir(launch.StateDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	return launch
}

func TestRegisteredMethodSetMatchesTheGolden(t *testing.T) {
	cases := []struct {
		name   string
		launch func(*testing.T) nativeLaunch
		want   []string
	}{
		{"launch without a host lifetime", func(t *testing.T) nativeLaunch { return stateful(t, launchFixture(t, false)) }, legacyMethods},
		{"retiring session with settings mutations", func(t *testing.T) nativeLaunch {
			launch := stateful(t, launchFixture(t, true))
			launch.HostLifetimeID, launch.ChildLaunchID, launch.SettingsMutations = "host-1", "child-1", true
			return launch
		}, retiringMethods},
		{"fresh session with settings mutations", func(t *testing.T) nativeLaunch {
			launch := stateful(t, launchFixture(t, true))
			launch.StartupMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.SettingsMutations = "fresh", "host-1", "child-1", true
			return launch
		}, freshMethods},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, lanes := registeredMethods(t, tc.launch(t))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("registered method set changed\nwant:\n%s\ngot:\n%s", strings.Join(tc.want, "\n"), strings.Join(got, "\n"))
			}
			if !maps.Equal(lanes, pollingLanes) {
				t.Fatalf("polling lanes = %v, want %v", lanes, pollingLanes)
			}
		})
	}
}

func TestModelBuildAdmission(t *testing.T) {
	for _, build := range []string{"", "dev", "preview", "owner-preview"} {
		l := stateful(t, launchFixture(t, true))
		l.BuildEnvironment = build
		names, _ := registeredMethods(t, l)
		if slices.Contains(names, "task.model.rollback") != (build != "") {
			t.Errorf("rollback availability for %q", build)
		}
	}
}
