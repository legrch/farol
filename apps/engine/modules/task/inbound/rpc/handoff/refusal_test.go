package handoff

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/invocation"
)

func TestFailuresKeepTheirCertainty(t *testing.T) {
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{capability.ErrHandoffHeld, "unknown", "TASK_OPERATION_IN_PROGRESS"},
		{task.ErrRevision, "refused", "TASK_REVISION_CHANGED"},
		{task.ErrDispatch, "refused", "TASK_DISPATCH_CHANGED"},
		{task.ErrInvalid, "refused", "TASK_INPUT_INVALID"},
		{task.ErrIdentity, "refused", "TASK_IDENTITY_MISMATCH"},
		{task.ErrNotFound, "refused", "TASK_NOT_FOUND"},
		{task.ErrConflict, "refused", "TASK_OPERATION_CONFLICT"},
		{task.ErrState, "refused", "TASK_STATE_REFUSED"},
		{task.ErrBusy, "refused", "TASK_PROJECT_BUSY"},
		{task.ErrUnsupported, "unavailable", "TASK_CAPABILITY_UNAVAILABLE"},
		{task.ErrUnavailable, "unavailable", "TASK_UNAVAILABLE"},
		{task.ErrUnknown, "unknown", "TASK_OUTCOME_UNKNOWN"},
		{errors.Join(task.ErrNotFound, task.ErrUnknown), "unknown", "TASK_OUTCOME_UNKNOWN"},
		{invocation.ErrAnswer, "unknown", "TASK_OUTCOME_UNKNOWN"},
		{errors.New("a path /private/journal"), "unknown", "TASK_OUTCOME_UNKNOWN"},
		{errors.Join(errors.New("detail"), task.ErrBusy), "refused", "TASK_PROJECT_BUSY"},
	} {
		out, err := refusal(c.err)
		if err != nil || out.Status != c.status || out.Code != c.code || out.Data != nil {
			t.Fatal(c.err, out, err)
		}
	}
}

func TestAgentRefusalsAreNamed(t *testing.T) {
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{task.ErrFullAccess, "refused", "TASK_FULL_ACCESS_REQUIRED"},
		{task.ErrAgentWorkspace, "refused", "TASK_AGENT_WORKSPACE_UNAVAILABLE"},
		{task.ErrAgentProject, "unavailable", "TASK_AGENT_PROJECT_UNAVAILABLE"},
		{task.ErrAgentModel, "unavailable", "TASK_AGENT_MODEL_UNAVAILABLE"},
		{errors.Join(task.ErrFullAccess, task.ErrUnknown), "unknown", "TASK_OUTCOME_UNKNOWN"},
	} {
		out, err := refusal(c.err)
		if err != nil || out.Status != c.status || out.Code != c.code || out.Data != nil {
			t.Error(c.err, out, err)
		}
	}
}

func TestCodexFailuresKeepTheirCertainty(t *testing.T) {
	answers := func(err error, status, code string) {
		t.Helper()
		out, failed := refusal(err)
		if failed != nil || out.Status != status || out.Code != code || out.Data != nil {
			t.Error(err, out, failed)
		}
	}
	// Written out: the words are the wire's.
	for _, code := range []string{
		"CODEX_DAEMON_UNAVAILABLE", "CODEX_DAEMON_IDENTITY_MISMATCH", "CODEX_DAEMON_START_UNKNOWN", "CODEX_AGENT_PREPARING",
		"CODEX_HOST_NOT_CONFIGURED", "CODEX_HOST_RECHECK_REQUIRED", "CODEX_HOST_SELECTION_INVALID",
		"CODEX_HOST_EXECUTABLE_UNSAFE", "CODEX_HOST_DISCOVERY_CANDIDATE_STALE", "CODEX_HOST_PROBE_FAILED",
		"CODEX_HOST_INCOMPATIBLE", "CODEX_HOST_VERSION_INVALID", "CODEX_HOST_DYNAMIC_TOOLS_UNAVAILABLE",
		"CODEX_HOST_TOOL_CORRELATION_UNAVAILABLE", "CODEX_HOST_DESCENDANT_OBSERVATION_UNAVAILABLE",
		"CODEX_HOST_AGENT_OBSERVATION_UNAVAILABLE", "CODEX_HOST_COMPACTION_UNAVAILABLE", "CODEX_HOST_SCHEMA_UNSAFE",
		"CODEX_HOST_SCHEMA_INVALID", "CODEX_HOST_HANDOFF_UNAVAILABLE", "CODEX_HOST_FOLLOWUP_UNAVAILABLE",
		"CODEX_HOST_MESSAGE_UNAVAILABLE", "CODEX_HOST_INTERRUPT_UNAVAILABLE",
	} {
		failure := &codex.Failure{Code: code, Detail: "/private/detail", Version: "9.9.9"}
		answers(failure, "unavailable", code)
		answers(fmt.Errorf("prepare /private/path: %w", failure), "unavailable", code)
		answers(errors.Join(task.ErrUnavailable, failure), "unavailable", code)
		answers(errors.Join(failure, task.ErrUnknown), "unknown", "TASK_OUTCOME_UNKNOWN")
	}
	for _, code := range []string{
		codex.TaskSourceChanged, codex.TaskSourceUnconfirmed, codex.SocketInvalid, codex.SocketAlias,
		codex.ProxyExited, codex.ProxyInvalidIdentity, codex.ProxyLaunchFailed, codex.ProxyPipeFailed,
		codex.ProxyProtocolError, codex.ProxyRPCError, codex.ProxyTimeout, codex.RouteUnavailable,
		codex.RouteRefused, codex.ObservationRefused, codex.SettingsUnavailable, "",
	} {
		answers(&codex.Failure{Code: code, Detail: "/private/detail"}, "unknown", "TASK_OUTCOME_UNKNOWN")
	}
	answers((*codex.Failure)(nil), "unknown", "TASK_OUTCOME_UNKNOWN")
	// The look for a project says itself that nothing was sent.
	answers(fmt.Errorf("%w: %w", task.ErrUnavailable, &codex.Failure{Code: codex.ProxyExited}), "unavailable", "TASK_UNAVAILABLE")
}
