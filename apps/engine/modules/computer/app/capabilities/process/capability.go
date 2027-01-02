// Package process is the engine of one command. It prepares, dispatches, reads,
// writes to, stops, waits for and captures that one child and nothing else, and
// reads the retained result of one under the current READ authority.
package process

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Deps are what the engine of one command is made of. A function is
// read at the call.
type Deps struct {
	// Gate gives each command a lock of its own.
	// Gate is the lock of one command.
	Gate func() gate.Gate
	// Clock is the root's.
	Clock func() clock.Clock
}

// Capability is the engine of one command.
type Capability struct {
	d Deps
}

var _ capabilityport.ProcessEngine = (*Capability)(nil)

// New returns the engine over d.
func New(d Deps) *Capability {
	return &Capability{d: d}
}

func fail(code string, unknown bool) error {
	return &domain.ProcessFailure{
		Code:    code,
		Unknown: unknown,
	}
}

func identifier(v string) bool {
	return process.Identifier(v)
}

func boundary(err error) error {
	var native *domain.NativeFailure
	if errors.As(err, &native) && !native.Unknown {
		if native.FilesystemUnsupported {
			return fail("PROCESS_FILESYSTEM_UNSUPPORTED", false)
		}
		return &domain.ProcessFailure{
			Code:                "PROCESS_NATIVE_REFUSED",
			NativeRefusalReason: domain.ParseNativeRefusalReason(string(native.Reason)),
		}
	}
	return fail("PROCESS_OUTCOME_UNKNOWN", true)
}
