package boot

import "github.com/legrch/farol/modules/task/desktop/delegation"

// The two trusted launcher flags form one optional selection. They are launch
// parsing, which the launch table names; the read itself is composed with Task.
type codexReadLaunchFlag = delegation.LaunchFlag

func decodeCodexReadLaunch(host, temp codexReadLaunchFlag, native bool) (*delegation.ReadLaunch, error) {
	return delegation.DecodeReadLaunch(host, temp, native)
}
