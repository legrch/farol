package repo

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ReservationStatus string

const (
	Reserved ReservationStatus = "reserved"
	Existing ReservationStatus = "existing"
)

type ProcessReceipt struct {
	Status ReservationStatus
	Intent process.Intent
}

// ErrOperationRecorded is in the chain of a refused Reserve when the journal
// held a record of the operation before this call, which therefore wrote
// nothing.
var ErrOperationRecorded = errors.New("process operation already recorded")

// ProcessReservation atomically publishes the exact intent before effects.
// Existing is observation only, including after restart. Nil/error/mismatched
// ACK is unknown. The root journal owner supplies this port; this module does
// not add a journal.
type ProcessReservation interface {
	ReserveProcess(context.Context, process.Intent) (*ProcessReceipt, error)
}

// ProcessJournal is the mutation journal as the connector's processes use it.
// There is no separate process journal, positive admission cache or handle
// registry.
type ProcessJournal interface {
	// ConnectorProcessReservation is this journal's reservation for one
	// original scope.
	ConnectorProcessReservation(process.ConnectorScope) (ProcessReservation, error)
	// PublishProcessTerminal durably publishes one original terminal result and
	// returns its lowercase hex digest.
	PublishProcessTerminal(context.Context, process.Completion) (string, error)
	// LoadProcessTerminal loads the original terminal result a process
	// published, for a cold read by the trusted client. A foreign result
	// answers as missing before the journal reads its output.
	LoadProcessTerminal(context.Context, LoadProcessTerminalParams) (*process.Completion, error)
	// LoadProcessOutput reads back chosen chunks of the result published with
	// the given digest, one slice each, for a process whose facts and chunk
	// digests are still held. Those prove the bytes, so a journal whose writer
	// is fenced still answers.
	LoadProcessOutput(context.Context, LoadProcessOutputParams) ([][]byte, error)
}

type LoadProcessTerminalParams struct {
	Identity mutation.Identity
	Client   identity.Client
}

type LoadProcessOutputParams struct {
	Identity mutation.Identity
	Digest   string
	Chunks   []process.OutputChunk
}
