package boot

import (
	"time"

	"github.com/legrch/farol/transport/cli"
)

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
