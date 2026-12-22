package boot

import (
	computerprocess "github.com/legrch/farol/modules/computer/contracts/process"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/modules/task/domain/task"
	claudeclient "github.com/legrch/farol/modules/task/infra/clients/claude"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	progress "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/intent"
	processpeer "github.com/legrch/farol/modules/task/infra/peer/process"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
)

// TaskRuntimeInputs is trusted Root composition, never a wire request. Route
// belongs to the ONE existing qualified Task Owner/journal lifetime. Codex is
// the existing concrete selected connection; Claude captures one deferred
// operation. Construction neither connects nor issues admission. Native
// capability qualification and retirement remain separate.
type TaskRuntimeInputs struct {
	Route     *taskrepo.Route
	Binding   task.Binding
	Authority port.Authority
	Delivery  port.Delivery
	Codex     *codexclient.Client
	Claude    *ClaudeTaskInputs
}
type ClaudeTaskInputs struct {
	Selection   claudeclient.Selection
	OperationID string
	Computer    *computerprocess.Contract
	Process     *ClaudeProcessInputs
}

// TaskRuntimeFailure is the adapter's refusal: a composition code passes to the
// caller unchanged.
type TaskRuntimeFailure = delegation.Failure

// TaskRuntime is one turn's contracts over one owned Task service.
type TaskRuntime = delegation.Runtime

func taskRuntimeUnavailable(code string) error { return &TaskRuntimeFailure{Code: code} }
func taskRuntimeError(err error) error         { return delegation.RuntimeFailure(err) }
func taskRuntimeMissing(v any) bool            { return delegation.Missing(v) }

// NewTaskRuntime performs only source composition. It never opens storage,
// resolves settings, probes a provider, prepares/spawns a process or changes
// admission. Existing Service/Owner behavior owns every later effect/reconnect.
func NewTaskRuntime(in TaskRuntimeInputs) (*TaskRuntime, error) {
	if err := delegation.CheckRuntime(in.Route, in.Binding, in.Authority); err != nil {
		return nil, err
	}
	switch in.Binding.Provider {
	case task.Codex:
		if in.Codex == nil {
			return nil, taskRuntimeUnavailable("TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE")
		}
		// Preserve the concrete Client's ObservedProvider implementation and
		// owning lifetime. Root closes it; this per-turn facade does not.
		return taskRuntime(in, in.Codex)
	case task.Claude:
		if in.Claude == nil {
			return nil, taskRuntimeUnavailable("TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE")
		}
		q := in.Claude.Selection
		if err := delegation.CheckSelection(in.Route, in.Binding, q.Binding, q.Scope); err != nil {
			return nil, err
		}
		selected, err := claudeclient.NewSelection(q)
		if err != nil {
			return nil, taskRuntimeError(err)
		}
		if in.Claude.Process != nil {
			// Normal composition uses the same selected Task route/journal. An
			// explicit trusted port remains available for bounded CPU composition;
			// a typed-nil port is invalid, not a request to choose another owner.
			selected := *in.Claude
			process := *selected.Process
			if process.Reservations == nil {
				reservation, err := newTaskProcessReservation(in.Route)
				if err != nil {
					return nil, err
				}
				process.Reservations = reservation
			}
			selected.Process = &process
			provider, err := newTaskClaudeProvider(&selected)
			if err != nil {
				return nil, err
			}
			return taskRuntime(in, provider)
		}
		if in.Claude.Computer == nil {
			return nil, taskRuntimeUnavailable("TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE")
		}
		_, err = processpeer.New(in.Claude.Computer, processpeer.Selection{OperationID: in.Claude.OperationID, RuntimeID: q.RuntimeID, SessionID: q.SessionID, ModelID: selected.Binding().Model, AdmissionID: q.AdmissionID})
		if err != nil {
			return nil, taskRuntimeError(err)
		}
		// A preselected contract cannot supply the missing deferred native
		// composition/qualification. Preserve the old unavailable boundary;
		// do not fabricate authority or infer a Host from a Prepare echo.
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
	default:
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_INPUT_INVALID")
	}
}

// Existing consumer ports permit labelled CPU aggregate doubles, matching the
// Computer root pattern. Public New accepts the concrete Codex Client or the
// deferred Claude/Computer composition; it accepts no caller-selected Provider
// map and keeps missing native qualification unavailable.
func taskRuntime(in TaskRuntimeInputs, provider port.Provider) (*TaskRuntime, error) {
	return delegation.Compose(delegation.Composition{Route: in.Route, Binding: in.Binding, Authority: in.Authority, Delivery: in.Delivery, Provider: provider, Fingerprint: intent.Fingerprint, Progress: progress.NewProgress})
}
