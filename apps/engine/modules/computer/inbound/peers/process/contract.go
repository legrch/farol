// Package process publishes independent selected-operation DTOs. It is not an
// exec-anything wire protocol, process lookup, task owner or admission authority.
package process

import (
	"context"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// engine is what this contract asks of one operation's process service.
type engine interface {
	Prepare(context.Context, processsvc.PrepareCommand) (*processsvc.PrepareResult, error)
	Dispatch(context.Context, processsvc.DispatchCommand) (*processsvc.DispatchResult, error)
	Output(context.Context, processsvc.OutputCommand) (*processsvc.OutputResult, error)
	Stop(context.Context, processsvc.StopCommand) (*processsvc.StopResult, error)
	Observer(context.Context, processsvc.ObserverQuery) (*processsvc.ObserverResult, error)
	ConnectorObserver(context.Context, processsvc.ConnectorObserverQuery) (*processsvc.ConnectorObserverResult, error)
}

type Contract struct{ service engine }

func New(service engine) (*Contract, error) {
	// A nil service must stay absent so that the constructor refuses it.
	if service == nil || service == (*processsvc.Service)(nil) {
		return nil, &Failure{Code: "PROCESS_UNAVAILABLE", Outcome: "refused", Retry: "never"}
	}
	return &Contract{service: service}, nil
}

type Failure struct {
	Code, Outcome, Retry string
	NativeRefusalReason  string
}

func (e *Failure) Error() string { return e.Code }
func failure(err error) error {
	switch v := processsvc.Boundary(err).(type) {
	case *processsvc.Failure:
		outcome := "refused"
		if v.Unknown {
			outcome = "outcome_unknown"
		}
		return &Failure{Code: v.Code, Outcome: outcome, Retry: "never", NativeRefusalReason: NativeRefusalReason(v.Code, string(v.NativeRefusalReason))}
	case *authority.Failure:
		return &Failure{Code: v.Code, Outcome: "refused", Retry: "never"}
	}
	return &Failure{Code: "PROCESS_UNAVAILABLE", Outcome: "outcome_unknown", Retry: "never"}
}

// Independent closed values; generated transport DTOs remain Core-owned.
type State string

const (
	Running  State = "running"
	Terminal State = "terminal"
	Exited   State = "exited"
	Unknown  State = "unknown"
)

type SupervisorState string

const (
	SupervisorRunning SupervisorState = "running"
	SupervisorExited  SupervisorState = "exited"
	SupervisorUnknown SupervisorState = "unknown"
)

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

type CancelStatus string

const (
	CancelRequested CancelStatus = "requested"
	AlreadyTerminal CancelStatus = "already_terminal"
	CancelUnknown   CancelStatus = "unknown"
)

// NativeRefusalReason maps only the native-refused public code. Unknown input
// is diagnostic unclassified, never a retry or outcome assertion.
func NativeRefusalReason(code, reason string) string {
	if code != "PROCESS_NATIVE_REFUSED" {
		return ""
	}
	switch reason {
	case "admission_policy", "confinement_policy", "executable_integrity", "workspace_root_identity", "cwd_fence", "directory_policy", "filesystem_policy", "runtime_integrity", "helper_preflight", "unclassified":
		return reason
	default:
		return "unclassified"
	}
}
