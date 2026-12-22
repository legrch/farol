package boot

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/pkg/profile"
)

// NativeLaunch is the trusted launch the shell metadata is decoded against.
type NativeLaunch = launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]

func shellLaunchFixture(t *testing.T) (json.RawMessage, NativeLaunch) {
	t.Helper()
	data, err := os.ReadFile("../tests/fixtures/shell-launch.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(data, &fixture) != nil {
		t.Fatal("invalid shared synthetic fixture")
	}
	return fixture.Payload, NativeLaunch{Profile: profile.Binding{ProfileID: "fixture-profile"}, Home: "/Users/fixture",
		HostLifetimeID: "fixture-host", ChildLaunchID: "fixture-child", SettingsMutations: true}
}

func TestShellLaunchSharedHostProjection(t *testing.T) {
	// Value decoding only. Shared fixture pins are synthetic, not qualification.
	raw, launch := shellLaunchFixture(t)
	config, err := decodeShellLaunch(raw, launch)
	if err != nil || config == nil {
		t.Fatal(err)
	}
	if config.RuntimeID != launch.ChildLaunchID || config.Home != launch.Home || config.Support.OS != "darwin" ||
		config.Support.ProtectedBundle.Path != "/Applications/Farol.app" || config.Support.ProtectedBundle.Identity.Inode != "42" ||
		config.Support.Backend.SHA256 != strings.Repeat("c", 64) || config.Watchdog.Executable != config.Support.Watchdog ||
		string(config.Watchdog.Source) != "// Synthetic watchdog fixture; never executed.\n" || len(config.Support.Executables) != 2 {
		t.Fatal("cross-language mapping changed")
	}
	for i := range raw {
		raw[i] = 0
	}
	if config.Support.ReleaseID != "fixture-release" {
		t.Fatal("decoded selection retained mutable input")
	}
}
