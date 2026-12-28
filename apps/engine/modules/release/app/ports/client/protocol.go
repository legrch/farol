package client

import (
	"errors"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// The closed failures of the helper codecs. A consumer matches the returned
// value itself, not its text, so a codec returns these values unwrapped.
var (
	ErrHelperEncoding = errors.New("helper_protocol_encoding")
	ErrHelperInput    = errors.New("helper_protocol_input")
	ErrHelperSize     = errors.New("helper_protocol_size")
)

// HelperCorrelation is the exact existing helper operation binding, not an
// admission or readiness witness. The application constructs it from the
// validated HelperRequest and compares every value before accepting continuation.
type HelperCorrelation struct {
	OperationID, Action  string
	Source, Target       release.HelperBuild
	PID                  int64
	ProcessStart         string
	RelaunchPresentation *string
	Predecessor          *release.HelperPredecessor
	LeaseIdentity        *release.HelperIdentity
}

type HelperHandoffFrame struct {
	Schema, Phase string
	Correlation   HelperCorrelation
	Error         *string
}

type HelperContinueFrame struct {
	Schema      string
	Correlation HelperCorrelation
}

// HelperProtocolCodec owns bounded structural JSON/encoding only. It rejects
// duplicate/unknown/missing keys, malformed Unicode, nulls and incorrect types.
// Handoff emits compact ASCII-safe JSON plus newline, preserving the existing
// producer's 4096-byte bound. Continue accepts one bounded complete JSON object.
// Inputs are not mutated during a call; outputs retain no mutable input aliases.
// Application phase, operation equality and admission remain with the consumer.
type HelperProtocolCodec interface {
	Handoff(HelperHandoffFrame) ([]byte, error)
	Continue([]byte) (HelperContinueFrame, error)
}

// HelperSenderCodec is the side of the process that starts the helper: the
// continuation it sends and what it accepts back. Each reader takes only the
// exact frame or line of the named operation.
type HelperSenderCodec interface {
	EncodeContinue(HelperContinueFrame) ([]byte, error)
	ClosedTerminal(operationID string, data []byte) (updater.Outcome, error)
	// HandoffError is the code that a frame of a refusal carries.
	HandoffError([]byte) (string, error)
	RefusedTerminal(operationID, code string, data []byte) (updater.Outcome, error)
}
