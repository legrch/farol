package boot

import "github.com/legrch/farol/modules/task/desktop/delegation"

// These two trusted launcher flags form one optional selection.
type codexReadLaunchFlag = delegation.LaunchFlag

func decodeCodexReadLaunch(host, temp codexReadLaunchFlag, native bool) (*NativeCodexReadSelection, error) {
	selected, err := delegation.DecodeReadLaunch(host, temp, native)
	return (*NativeCodexReadSelection)(selected), err
}
