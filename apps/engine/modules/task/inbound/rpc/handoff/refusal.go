package handoff

import (
	"errors"
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/pkg/envelope"
)

// failures names what each refusal of the handoff operations is on the wire.
// Anything else is unknown.
var failures = []struct {
	err    error
	status string
}{
	// Another call is running the operation: never a refusal.
	{capabilityport.ErrHandoffHeld, "unknown"},
	{domain.ErrRevision, "refused"},
	{domain.ErrDispatch, "refused"},
	{domain.ErrInvalid, "refused"},
	{domain.ErrIdentity, "refused"},
	{domain.ErrNotFound, "refused"},
	{domain.ErrConflict, "refused"},
	{domain.ErrState, "refused"},
	{domain.ErrBusy, "refused"},
	{domain.ErrFullAccess, "refused"},
	{domain.ErrAgentWorkspace, "refused"},
	{domain.ErrProjectChanged, "refused"},
	{domain.ErrAgentProject, "unavailable"},
	{domain.ErrAgentModel, "unavailable"},
	{domain.ErrUnsupported, "unavailable"},
	{domain.ErrUnavailable, "unavailable"},
}

// preflight are the codes of a *domain.CodexFailure that preparing agent work gives
// before anything of a task is sent: each is unavailable under its own code. A
// failure of any other code can come after a native effect.
var preflight = []string{
	codex.AccountChanged, codex.ConnectionUnavailable, codex.ModelsUnreadable, codex.ProjectsUnreadable, codex.SelectionChanged,
	codex.DaemonUnavailable, codex.DaemonIdentityMismatch, codex.DaemonStartUnknown, codex.AgentPreparing,
	codex.HostNotConfigured, codex.SelectionInvalid, codex.ExecutableUnsafe, codex.CandidateStale,
	codex.ProbeFailed, codex.Incompatible, codex.VersionInvalid, codex.DynamicToolsLacking, codex.CorrelationLacking,
	codex.DescendantsLacking, codex.AgentsLacking, codex.CompactionLacking, codex.SchemaUnsafe, codex.SchemaInvalid,
	codex.HandoffLacking, codex.FollowupLacking, codex.MessageLacking, codex.InterruptLacking,
}

// refusal answers a failed call. It carries no data. An error that nothing here
// names, and an answer that the wire cannot carry, leave the outcome unknown.
func refusal(err error) (*envelope.Outcome, error) {
	code := func(err error) string {
		// The wire has one name for a request that does not read.
		if errors.Is(err, domain.ErrInvalid) {
			return "TASK_INPUT_INVALID"
		}
		return err.Error()
	}
	// Uncertainty wins over any refusal joined to it.
	if !errors.Is(err, domain.ErrUnknown) {
		// Only the code of a failure is told, also where it is wrapped with
		// domain.ErrUnavailable.
		var failed *domain.CodexFailure
		if errors.As(err, &failed) && failed != nil && slices.Contains(preflight, failed.Code) {
			return &envelope.Outcome{
				Status: "unavailable",
				Code:   failed.Code,
			}, nil
		}
		for _, known := range failures {
			if errors.Is(err, known.err) {
				return &envelope.Outcome{
					Status: known.status,
					Code:   code(known.err),
				}, nil
			}
		}
	}
	return &envelope.Outcome{
		Status: "unknown",
		Code:   domain.ErrUnknown.Error(),
	}, nil
}
