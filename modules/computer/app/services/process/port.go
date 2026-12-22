// Package process owns one selected process operation, not a task lifecycle.
// It has two roots. Service is the engine of ONE selected process: it
// prepares, dispatches, outputs, stops, waits for and captures that one child
// and nothing else, so the engine owns the name Service. Connector is the
// connector process operations of one root (Start, Shell, Read, Cancel,
// Retain, Audit and Drain): it admits each attempt on the root's shared
// operation ledger and gives it its own Service. The two share one package,
// so the engine's verbs differ from the Connector's.
package process

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/modules/computer/domain/process"
)

// The launch types live in the process launch port; these names stay for the
// process owners and producers that use them.
type (
	Execution       = port.Execution
	Seal            = port.Seal
	SpawnRequest    = port.Spawn
	Prepared        = port.Prepared
	RootState       = port.RootState
	Cleanup         = port.Cleanup
	SupervisorState = port.SupervisorState
	Window          = port.Window
	Observation     = port.Observation
	CancelStatus    = port.CancelStatus
	CancelReceipt   = port.CancelReceipt
	Child           = port.Child
	Invocation      = processdomain.Invocation
	Selected        = port.Selected
	PolicyBound     = port.PolicyBound
)

const (
	RootRunning       = port.RootRunning
	RootExited        = port.RootExited
	CleanupPending    = port.CleanupPending
	CleanupConfirmed  = port.CleanupConfirmed
	CleanupUnverified = port.CleanupUnverified
	SupervisorRunning = port.SupervisorRunning
	SupervisorExited  = port.SupervisorExited
	SupervisorUnknown = port.SupervisorUnknown
	CancelRequested   = port.CancelRequested
	AlreadyTerminal   = port.AlreadyTerminal
	CancelUnknown     = port.CancelUnknown
)

type Gate interface {
	Lock()
	Unlock()
}

type Intent struct {
	OperationID string
	Binding     port.TaskBinding
	Seal        Seal
	Deadline    time.Time
}

type ReservationStatus string

const (
	Reserved ReservationStatus = "reserved"
	Existing ReservationStatus = "existing"
)

type ReservationReceipt struct {
	Status ReservationStatus
	Intent Intent
}

// Reserve atomically publishes the exact intent before effects. Existing is
// observation only, including after restart. Nil/error/mismatched ACK is unknown.
// The root journal owner supplies this port; this module does not add a journal.
type Reservation interface {
	Reserve(context.Context, Intent) (*ReservationReceipt, error)
}

// ChildCompletion is an optional internal notification from the SAME child.
// It waits for the existing lifecycle owner, without another OS wait, lookup,
// probe, signal or polling. Success is not terminal, drained-output or cleanup
// proof and grants no READ admission, disclosure, renewal or recovery authority.
type ChildCompletion interface {
	WaitForCompletion(context.Context) error
}

// NativeFailure classifies a one-attempt boundary result without disclosing OS
// errors/paths. Unknown is irreversible here; it never authorizes another effect.
type NativeFailure struct {
	Reason  NativeRefusalReason
	Unknown bool
	// FilesystemUnsupported is a measured pre-start class mismatch, not an OS message.
	FilesystemUnsupported bool
}

func (e *NativeFailure) Error() string { return "PROCESS_NATIVE_UNAVAILABLE" }

// Scope comes from the trusted selected runtime producer, never a request. It
// is correlation/policy context, not admission or native qualification proof.
type Scope struct {
	RuntimeID, WorkspaceID, Root, Cwd string
	RootIdentity                      authority.RootIdentity
	Write                             bool
}

// InvocationPreparer constructs one immutable launch without process/provider
// effects, journal publication or authority renewal. IO (if needed for read-only
// preparation) runs outside owner callbacks. No unapproved executor fallback.
type InvocationPreparer interface {
	Scope() Scope
	Prepare(context.Context, Invocation) (Selected, error)
}
