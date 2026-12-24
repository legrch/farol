package launch

import (
	"time"

	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	"github.com/legrch/farol/pkg/pipe"
)

const (
	// shellDescriptor is the only descriptor the launcher may hand the Shell
	// metadata on.
	shellDescriptor = 3
	shellDeadline   = 2 * time.Second
)

// shell owns descriptor in this child, selected only by the explicit flag. No
// filename, alternate descriptor, stdin fallback or second read attempt exists.
// Only an inherited descriptor is claimed: one this process opened itself is
// refused untouched. A bounded EOF read must finish before parsing or native composition. Every
// failure is the same settled refusal and discloses no cause.
func shell[F any, P Flag[F], R Read, S any](dependencies Dependencies[F, P, R, S], descriptor int, launch Launch[R, S]) (S, error) {
	var none S
	pipe, err := pipe.Claim(descriptor, "farol-shell-launch")
	if err != nil {
		return none, shellRefusal()
	}
	raw, err := pipe.Read(time.Now().Add(shellDeadline), dependencies.ShellLimit)
	if err != nil {
		return none, shellRefusal()
	}
	selection, err := dependencies.DecodeShell(raw, launch)
	if err != nil {
		return none, shellRefusal()
	}
	return selection, nil
}

func shellRefusal() error {
	return &processct.Failure{Code: "SHELL_LAUNCH_METADATA_INVALID", Outcome: "refused", Retry: "never"}
}
