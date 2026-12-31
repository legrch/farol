package launch

import (
	"time"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/pkg/pipe"
)

const (
	// shellDescriptor is the only descriptor the launcher may hand the Shell
	// metadata on.
	shellDescriptor = 3
	shellDeadline   = 2 * time.Second
)

// shellPayload owns descriptor in this child, selected only by the explicit
// flag. No filename, alternate descriptor, stdin fallback or second read attempt
// exists. Only an inherited descriptor is claimed: one this process opened itself
// is refused untouched. A bounded EOF read must finish before parsing or native
// composition. Every failure is the same settled refusal and discloses no cause.
func shellPayload(descriptor int, limit int64) ([]byte, error) {
	claimedPipe, err := pipe.Claim(descriptor, "farol-shell-launch")
	if err != nil {
		return nil, shellRefusal()
	}
	raw, err := claimedPipe.Read(time.Now().Add(shellDeadline), limit)
	if err != nil {
		return nil, shellRefusal()
	}
	return raw, nil
}

func decodeShell[F any, P Flag[F], R Read, S any](dependencies Dependencies[F, P, R, S], raw []byte, launch Launch[R, S]) (S, error) {
	selection, err := dependencies.DecodeShell(raw, launch)
	if err != nil {
		var none S
		return none, shellRefusal()
	}
	return selection, nil
}

func shellRefusal() error {
	return &processdomain.Failure{Code: "SHELL_LAUNCH_METADATA_INVALID"}
}
