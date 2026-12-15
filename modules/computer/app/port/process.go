package port

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

// The process launch port: what a trusted native producer of one selected
// process operation offers the process service, and what the service gives
// it. The process service and its infrastructure producers share these
// types; neither owns the other.

// Execution is the SAME immutable lease selected before this operation. Neither
// construction nor Binding grants admission. There is no renewal method here.
type Execution interface {
	ExecutionAccessRepository
	Deadline() time.Time
}

// Seal is immutable correlation from a trusted prepared native launch. It is
// never supplied by a request and is not itself permission or confinement proof.
type Seal struct {
	Digest, WorkspaceID, Root, Cwd string
	RootIdentity                   authority.RootIdentity
	Write                          bool
}

// Spawn is the one start attempt of a prepared launch.
type Spawn struct {
	Deadline time.Time
	// Check re-observes the selected current owners after native preparation and
	// immediately before the one start attempt, outside every app/owner gate.
	Check func(context.Context) error
}

// Prepared is a selected launch, never a lookup by body IDs. Spawn is one attempt.
// Its producer owns the exact child, output, deadline and cancellation request.
// It must not automatically signal again after a refused/unknown signal.
type Prepared interface {
	Seal() Seal
	Spawn(context.Context, Spawn) (Child, error)
}

type RootState string

const (
	RootRunning RootState = "running"
	RootExited  RootState = "exited"
)

type Cleanup string

const (
	CleanupPending    Cleanup = "pending"
	CleanupConfirmed  Cleanup = "confirmed"
	CleanupUnverified Cleanup = "unverified"
)

// SupervisorState describes the original execution owner, not its descendants.
// Empty retains the legacy route without a supervisor witness. Exited requires
// the original helper Wait and its complete, unfenced root/output report.
type SupervisorState string

const (
	SupervisorRunning SupervisorState = "running"
	SupervisorExited  SupervisorState = "exited"
	SupervisorUnknown SupervisorState = "unknown"
)

type Window struct{ StdoutOffset, StderrOffset uint64 }

type Observation struct {
	Supervisor                                                                  SupervisorState
	Handle                                                                      string
	Root                                                                        RootState
	Waited                                                                      bool
	ExitCode                                                                    *int
	ExitSignal                                                                  int
	GroupCleanup, DescendantCleanup                                             Cleanup
	Stdout, Stderr                                                              []byte
	StdoutOffset, StderrOffset, StdoutNext, StderrNext                          uint64
	StdoutBytes, StderrBytes                                                    uint64
	OutputLimitReached, OutputDrained, CancelRequested, TimedOut, AuthorityLost bool
}

type CancelStatus string

const (
	CancelRequested CancelStatus = "requested"
	AlreadyTerminal CancelStatus = "already_terminal"
	CancelUnknown   CancelStatus = "unknown"
)

type CancelReceipt struct {
	Handle string
	Status CancelStatus
}

type Child interface {
	Handle() string
	Read(context.Context, Window) (*Observation, error)
	Cancel(context.Context) (*CancelReceipt, error)
}

// Invocation is the exact consumer-selected CLI input. AdmissionID must match
// the selected lease's existing Grant.AuthorityID. Session/model are exact opaque
// provider correlation, not entitlement, permission or latest-session lookup.
type Invocation struct {
	RuntimeID, SessionID, ModelID, AdmissionID string
	Arguments                                  []string
	Input                                      []byte
}

func (v Invocation) Clone() Invocation {
	v.Arguments = append([]string(nil), v.Arguments...)
	v.Input = append([]byte(nil), v.Input...)
	return v
}

// Selected binds the prepared seal to an independent exact invocation copy.
// Seal/Invocation/Scope are pure immutable value observations, never native IO.
// Its digest covers runtime/session/model/admission, args/stdin and trusted
// executable/environment/root policy. It never persists command text itself.
type Selected interface {
	Prepared
	Invocation() Invocation
}

// PolicyBound is a pure comparison with the SAME current coherent authority
// snapshot. It runs under WithSnapshot and must perform no IO, evidence lookup,
// admission or renewal. A prepared restrictive profile cannot use another
// participant's broader policy just because cwd is still permitted.
type PolicyBound interface {
	MatchesPolicy(AccessSnapshot) bool
}

type ObservedWorkspace struct {
	WorkspaceID, Root string
	RootIdentity      authority.RootIdentity
}

// ObservationWorkspace is a trusted, fixed workspace selection, never a body
// path or mutable callback. Its producer re-observes the physical root using
// qualified no-follow semantics on EVERY call; saved approval metadata is not
// fresh physical proof. Calls run before owner gates and must not mutate,
// execute, renew admission, select another root or automatically retry failure.
type ObservationWorkspace interface {
	ObserveWorkspace(context.Context) (*ObservedWorkspace, error)
}

// ShellInput is the request input of one connector shell command inside an
// existing workspace. It never selects an executable, environment, root,
// deadline, authority or native qualification.
type ShellInput struct {
	WorkspaceID, RelativeCwd, Command, Stdin string
	Write                                    bool
}

// ShellSelection is a trusted, already qualified shell producer. It consumes
// the SAME admitted execution lease, may inspect native inputs, and returns a
// prepared launch with its fixed physical workspace observer. It must not
// reserve, spawn or signal.
type ShellSelection func(context.Context, Execution, ShellInput) (Prepared, ObservationWorkspace, error)
