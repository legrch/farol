package boot

import (
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/transport/desktop"
)

// This file holds what the launch table names: the two decoders boot supplies
// to it. The selected read itself is composed with Task.

// The two trusted launcher flags form one optional selection.
type codexReadLaunchFlag = delegation.LaunchFlag

func decodeCodexReadLaunch(host, temp codexReadLaunchFlag, native bool) (*delegation.ReadLaunch, error) {
	return delegation.DecodeReadLaunch(host, temp, native)
}

// decodeShellLaunch decodes the inherited Shell metadata against what the host
// already fixed about this child.
func decodeShellLaunch(raw []byte, launch NativeLaunch) (*shellinfra.Config, error) {
	return shellinfra.DecodeLaunch(raw, shellinfra.Launch{BuildID: BuildID, ProfileID: launch.Profile.ProfileID, HostLifetimeID: launch.HostLifetimeID,
		ChildLaunchID: launch.ChildLaunchID, Home: launch.Home, SettingsMutations: launch.SettingsMutations}, desktop.ValidID)
}
