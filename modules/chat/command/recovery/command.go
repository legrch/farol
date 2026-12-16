// Package recovery is the inbound adapter of Chat's closed-profile recovery
// commands. It parses each command's flags and frames, runs one Chat recovery
// operation under the command's deadline, and maps the outcome to the
// command's bytes, host acknowledgement and exit code.
package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/emptyrecovery"
	"github.com/legrch/farol/pkg/ipc"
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

// Dependencies are what the commands need from their caller.
type Dependencies struct {
	Inspect         Inspect
	Prepare         Prepare
	InspectPrepared InspectPrepared
	// BuildID is the running build: --expected-build must name it, and the
	// output lines carry it.
	BuildID string
	// Now starts each command's deadline.
	Now func() time.Time
}

// decode strictly decodes one canonical JSON value of T: valid JSON, exact
// field spellings, every digest exactly its length of bytes, no unknown field
// and nothing after the value.
func decode[T any](raw []byte, value *T) bool {
	if ipc.ValidateJSON(raw) != nil || !ipc.CanonicalFields(raw, reflect.TypeFor[T]()) || !ipc.ExactByteArrays(raw, reflect.TypeFor[T]()) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(value) == nil && d.Decode(new(any)) == io.EOF
}

// line writes value as one JSON line; a short write is io.ErrShortWrite.
func line(out io.Writer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	n, err := out.Write(encoded)
	if err == nil && n != len(encoded) {
		err = io.ErrShortWrite
	}
	return err
}

// selected reports whether a decoded selection left its profile to the flags.
func selected(in port.EmptyRecoveryInput) bool { return in.Profile == (port.RecoveryProfile{}) }
