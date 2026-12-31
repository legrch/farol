package handoff

import (
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/envelope"
)

// failures names what each refusal of the handoff operations is on the wire.
// Anything else is unknown.
var failures = []struct {
	err    error
	status string
}{
	// Another call is running the operation: never a refusal.
	{capability.ErrHandoffHeld, "unknown"},
	{handoffsvc.ErrRevision, "refused"},
	{handoffsvc.ErrDispatch, "refused"},
	{task.ErrInvalid, "refused"},
	{task.ErrIdentity, "refused"},
	{task.ErrNotFound, "refused"},
	{task.ErrConflict, "refused"},
	{task.ErrState, "refused"},
	{task.ErrBusy, "refused"},
	{task.ErrFullAccess, "refused"},
	{task.ErrAgentWorkspace, "refused"},
	{task.ErrAgentProject, "unavailable"},
	{task.ErrAgentModel, "unavailable"},
	{task.ErrUnsupported, "unavailable"},
	{task.ErrUnavailable, "unavailable"},
}

// preflight are the codes of a *codex.Failure that preparing agent work gives
// before anything of a task is sent: each is unavailable under its own code. A
// failure of any other code can come after a native effect.
var preflight = []string{
	codex.DaemonUnavailable, codex.DaemonIdentityMismatch, codex.DaemonStartUnknown, codex.AgentPreparing,
	codex.HostNotConfigured, codex.HostRecheck, codex.SelectionInvalid, codex.ExecutableUnsafe, codex.CandidateStale,
	codex.ProbeFailed, codex.Incompatible, codex.VersionInvalid, codex.DynamicToolsLacking, codex.CorrelationLacking,
	codex.DescendantsLacking, codex.AgentsLacking, codex.CompactionLacking, codex.SchemaUnsafe, codex.SchemaInvalid,
	codex.HandoffLacking, codex.FollowupLacking, codex.MessageLacking, codex.InterruptLacking,
}

// refusal answers a failed call. It carries no data. An error that nothing here
// names, and an answer that the wire cannot carry, leave the outcome unknown.
func refusal(err error) (*envelope.Outcome, error) {
	code := func(err error) string {
		// The wire has one name for a request that does not read.
		if errors.Is(err, task.ErrInvalid) {
			return "TASK_INPUT_INVALID"
		}
		return err.Error()
	}
	// Uncertainty wins over any refusal joined to it.
	if !errors.Is(err, task.ErrUnknown) {
		// Only the code of a failure is told, also where it is wrapped with
		// task.ErrUnavailable.
		var failed *codex.Failure
		if errors.As(err, &failed) && failed != nil && slices.Contains(preflight, failed.Code) {
			return &envelope.Outcome{Status: "unavailable", Code: failed.Code}, nil
		}
		for _, known := range failures {
			if errors.Is(err, known.err) {
				return &envelope.Outcome{Status: known.status, Code: code(known.err)}, nil
			}
		}
	}
	return &envelope.Outcome{Status: "unknown", Code: task.ErrUnknown.Error()}, nil
}
