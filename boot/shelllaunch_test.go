package boot

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	processct "github.com/legrch/farol/modules/computer/contracts/process"
)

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
	return fixture.Payload, NativeLaunch{Profile: ProfileBinding{ProfileID: "fixture-profile"}, Home: "/Users/fixture",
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

// Every refusal is the same settled process failure, and the size bound is
// inclusive: JSON padding is the only way to reach it with a valid payload.
func TestShellLaunchRefusalAndSizeBoundAreExact(t *testing.T) {
	raw, launch := shellLaunchFixture(t)
	padded := func(size int) []byte {
		return append(append([]byte(nil), raw...), bytes.Repeat([]byte(" "), size-len(raw))...)
	}
	if config, err := decodeShellLaunch(padded(shellLaunchMaximumBytes), launch); err != nil || config == nil {
		t.Fatal("payload at the bound refused", err)
	}
	config, err := decodeShellLaunch(padded(shellLaunchMaximumBytes+1), launch)
	failure, ok := err.(*processct.Failure)
	if config != nil || !ok || *failure != (processct.Failure{Code: "SHELL_LAUNCH_METADATA_INVALID", Outcome: "refused", Retry: "never"}) {
		t.Fatal("oversize refusal changed", config, err)
	}
}
