package boot

import (
	"time"

	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/transport/cli"
	"github.com/legrch/farol/transport/desktop"
)

const shellLaunchMaximumBytes = shellinfra.LaunchMaximumBytes

func shellLaunchRefusal() error { return connectorProcessRefusal("SHELL_LAUNCH_METADATA_INVALID") }

// Run owns descriptor 3 in this child, selected only by the explicit flag. No
// filename, alternate descriptor, stdin fallback or second read attempt exists.
// A bounded EOF read must finish before parsing or native composition.
func readShellLaunchPipe() ([]byte, error) {
	raw, err := cli.ReadPipe(3, "farol-shell-launch", time.Now().Add(2*time.Second), shellLaunchMaximumBytes)
	if err != nil {
		return nil, shellLaunchRefusal()
	}
	return raw, nil
}

func decodeShellLaunch(raw []byte, launch NativeLaunch) (*shellinfra.Config, error) {
	config, err := shellinfra.DecodeLaunch(raw, shellinfra.Launch{BuildID: BuildID, ProfileID: launch.Profile.ProfileID, HostLifetimeID: launch.HostLifetimeID,
		ChildLaunchID: launch.ChildLaunchID, Home: launch.Home, SettingsMutations: launch.SettingsMutations}, desktop.ValidID)
	if err != nil {
		return nil, shellLaunchRefusal()
	}
	return config, nil
}
