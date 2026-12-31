// Package process is the engine of one command. It prepares, dispatches, reads,
// writes to, stops, waits for and captures that one child and nothing else, and
// reads the retained result of one under the current READ authority.
package process

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Dependencies are what the engine of one command is made of. A function is
// read at the call.
type Dependencies struct {
	// Gate gives each command a lock of its own.
	// Gate is the lock of one command.
	Gate func() gate.Gate
	// Clock is the root's.
	Clock func() port.Clock
}

// Capability is the engine of one command.
type Capability struct{ d Dependencies }

var _ capability.ProcessEngine = (*Capability)(nil)

// New returns the engine over d.
func New(d Dependencies) *Capability {
	return &Capability{d: d}
}

func fail(code string, unknown bool) error {
	return &processdomain.Failure{Code: code, Unknown: unknown}
}

func identifier(v string) bool {
	return processdomain.Identifier(v)
}

func boundary(err error) error {
	var native *processdomain.NativeFailure
	if errors.As(err, &native) && !native.Unknown {
		if native.FilesystemUnsupported {
			return fail("PROCESS_FILESYSTEM_UNSUPPORTED", false)
		}
		return &processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: processdomain.ParseNativeRefusalReason(string(native.Reason))}
	}
	return fail("PROCESS_OUTCOME_UNKNOWN", true)
}
