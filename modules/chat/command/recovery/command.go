// Package recovery is the inbound adapter of Chat's closed-profile recovery
// commands. It parses each command's flags and frames, runs one Chat recovery
// operation under the command's deadline, and maps the outcome to the
// command's bytes, host acknowledgement and exit code.
package recovery

import (
	"bufio"
	"context"
	"io"
	"reflect"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/emptyrecovery"
	"github.com/legrch/farol/modules/chat/app/services/preservation"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/cli"
)

// Timeout bounds every recovery command; each command starts it at the moment
// it always has.
const Timeout = 5 * time.Second

// Inspect runs one empty recovery inspection; it has the signature of
// emptyrecovery.Service.Inspect.
type Inspect func(context.Context, emptyrecovery.InspectCommand) (*emptyrecovery.InspectResult, error)

// Prepare runs one empty recovery preparation; it has the signature of
// emptyrecovery.Service.Prepare.
type Prepare func(context.Context, emptyrecovery.PrepareCommand) (*emptyrecovery.PrepareResult, error)

// InspectPrepared runs one prepared recovery inspection; it has the signature
// of emptyrecovery.Service.InspectPrepared.
type InspectPrepared func(context.Context, emptyrecovery.InspectPreparedCommand) (*emptyrecovery.InspectPreparedResult, error)

// Observe runs one preserved-profile observation; it has the signature of
// preservation.Service.Observe.
type Observe func(context.Context, preservation.ObserveQuery) (*preservation.ObserveResult, error)

// Discover runs one preserved-profile discovery; it has the signature of
// preservation.Service.Discover.
type Discover func(context.Context, preservation.DiscoverQuery) (*preservation.DiscoverResult, error)

// Preserve runs one preserved-profile preparation; it has the signature of
// preservation.Service.Preserve.
type Preserve func(context.Context, preservation.PreserveCommand) (*preservation.PreserveResult, error)

// Dependencies are what the commands need from their caller.
type Dependencies struct {
	Inspect         Inspect
	Prepare         Prepare
	InspectPrepared InspectPrepared
	Observe         Observe
	Discover        Discover
	Preserve        Preserve
	// BuildID is the running build: --expected-build must name it, and the
	// output lines carry it.
	BuildID string
	// Now starts each command's deadline. The preserved-profile commands
	// also compare their original budget against it.
	Now func() time.Time
}

// decode is ipc.Decode, kept under the name the family's files and tests use.
func decode[T any](raw []byte, value *T) bool { return ipc.Decode(raw, value) }

// line is cli.Line, kept under the name the family's files and tests use.
func line(out io.Writer, value any) error { return cli.Line(out, value) }

// selected reports whether a decoded selection left its profile to the flags.
func selected(in port.EmptyRecoveryInput) bool { return in.Profile == (port.RecoveryProfile{}) }

// acknowledge reads the host's acknowledgement line: at most 4096 bytes of
// one canonical JSON value that gives exactly the publication, every field
// present and every digest exactly its length. Any other line, or none, is
// handoff.Unknown; the caller compares the publication with the one it
// published.
func acknowledge(reader *bufio.Reader) (port.HandoffPublication, error) {
	raw, err := reader.ReadSlice('\n')
	if err != nil || len(raw) > 4096 || ipc.ValidateJSON(raw) != nil {
		return port.HandoffPublication{}, handoff.Unknown
	}
	var response struct{ Publication port.HandoffPublication }
	if !decode(raw, &response) || !ipc.PresentFields(raw, reflect.TypeOf(response)) {
		return port.HandoffPublication{}, handoff.Unknown
	}
	return response.Publication, nil
}
