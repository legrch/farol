package handoff

import (
	"errors"
	"fmt"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/pkg/invocation"
)

func TestFailuresKeepTheirCertainty(t *testing.T) {
	for _, c := range []struct {
		err    error
		status string
		code   string
	}{
		{capabilityport.ErrHandoffHeld, "unknown", "TASK_OPERATION_IN_PROGRESS"},
		{domain.ErrRevision, "refused", "TASK_REVISION_CHANGED"},
		{domain.ErrDispatch, "refused", "TASK_DISPATCH_CHANGED"},
		{domain.ErrInvalid, "refused", "TASK_INPUT_INVALID"},
		{domain.ErrIdentity, "refused", "TASK_IDENTITY_MISMATCH"},
		{domain.ErrNotFound, "refused", "TASK_NOT_FOUND"},
		{domain.ErrConflict, "refused", "TASK_OPERATION_CONFLICT"},
		{domain.ErrState, "refused", "TASK_STATE_REFUSED"},
		{domain.ErrBusy, "refused", "TASK_PROJECT_BUSY"},
		{domain.ErrUnsupported, "unavailable", "TASK_CAPABILITY_UNAVAILABLE"},
		{domain.ErrUnavailable, "unavailable", "TASK_UNAVAILABLE"},
		{domain.ErrUnknown, "unknown", "TASK_OUTCOME_UNKNOWN"},
		{errors.Join(domain.ErrNotFound, domain.ErrUnknown), "unknown", "TASK_OUTCOME_UNKNOWN"},
		{invocation.ErrAnswer, "unknown", "TASK_OUTCOME_UNKNOWN"},
		{errors.New("a path /private/journal"), "unknown", "TASK_OUTCOME_UNKNOWN"},
		{errors.Join(errors.New("detail"), domain.ErrBusy), "refused", "TASK_PROJECT_BUSY"},
	} {
		out, err := refusal(c.err)
		if err != nil || out.Status != c.status || out.Code != c.code || out.Data != nil {
			t.Fatal(c.err, out, err)
		}
	}
}

func TestAgentRefusalsAreNamed(t *testing.T) {
	for _, c := range []struct {
		err    error
		status string
		code   string
	}{
		{domain.ErrFullAccess, "refused", "TASK_FULL_ACCESS_REQUIRED"},
		{domain.ErrAgentWorkspace, "refused", "TASK_AGENT_WORKSPACE_UNAVAILABLE"},
		{domain.ErrAgentProject, "unavailable", "TASK_AGENT_PROJECT_UNAVAILABLE"},
		{domain.ErrAgentModel, "unavailable", "TASK_AGENT_MODEL_UNAVAILABLE"},
		{errors.Join(domain.ErrFullAccess, domain.ErrUnknown), "unknown", "TASK_OUTCOME_UNKNOWN"},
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
		"CODEX_ACCOUNT_CHANGED", "CODEX_CONNECTION_UNAVAILABLE", "CODEX_MODELS_UNREADABLE", "CODEX_PROJECTS_UNREADABLE", "CODEX_SELECTION_CHANGED",
		"CODEX_DAEMON_UNAVAILABLE", "CODEX_DAEMON_IDENTITY_MISMATCH", "CODEX_DAEMON_START_UNKNOWN", "CODEX_AGENT_PREPARING",
		"CODEX_HOST_NOT_CONFIGURED", "CODEX_HOST_SELECTION_INVALID",
		"CODEX_HOST_EXECUTABLE_UNSAFE", "CODEX_HOST_DISCOVERY_CANDIDATE_STALE", "CODEX_HOST_PROBE_FAILED",
		"CODEX_HOST_INCOMPATIBLE", "CODEX_HOST_VERSION_INVALID", "CODEX_HOST_DYNAMIC_TOOLS_UNAVAILABLE",
		"CODEX_HOST_TOOL_CORRELATION_UNAVAILABLE", "CODEX_HOST_DESCENDANT_OBSERVATION_UNAVAILABLE",
		"CODEX_HOST_AGENT_OBSERVATION_UNAVAILABLE", "CODEX_HOST_COMPACTION_UNAVAILABLE", "CODEX_HOST_SCHEMA_UNSAFE",
		"CODEX_HOST_SCHEMA_INVALID", "CODEX_HOST_HANDOFF_UNAVAILABLE", "CODEX_HOST_FOLLOWUP_UNAVAILABLE",
		"CODEX_HOST_MESSAGE_UNAVAILABLE", "CODEX_HOST_INTERRUPT_UNAVAILABLE",
	} {
		failure := &domain.CodexFailure{
			Code:    code,
			Detail:  "/private/detail",
			Version: "9.9.9",
		}
		answers(failure, "unavailable", code)
		answers(fmt.Errorf("prepare /private/path: %w", failure), "unavailable", code)
		answers(errors.Join(domain.ErrUnavailable, failure), "unavailable", code)
		answers(errors.Join(failure, domain.ErrUnknown), "unknown", "TASK_OUTCOME_UNKNOWN")
	}
	for _, code := range []string{
		codex.TaskSourceChanged, codex.TaskSourceUnconfirmed, codex.SocketInvalid, codex.SocketAlias,
		codex.ProxyExited, codex.ProxyInvalidIdentity, codex.ProxyLaunchFailed, codex.ProxyPipeFailed,
		codex.ProxyProtocolError, codex.ProxyRPCError, codex.ProxyTimeout, codex.RouteUnavailable,
		codex.RouteRefused, "CODEX_TASK_OBSERVATION_REFUSED", "SETTINGS_UNAVAILABLE", "",
	} {
		answers(&domain.CodexFailure{
			Code:   code,
			Detail: "/private/detail",
		}, "unknown", "TASK_OUTCOME_UNKNOWN")
	}
	answers((*domain.CodexFailure)(nil), "unknown", "TASK_OUTCOME_UNKNOWN")
	// The look for a project says itself that nothing was sent.
	answers(fmt.Errorf("%w: %w", domain.ErrUnavailable, &domain.CodexFailure{Code: codex.ProxyExited}), "unavailable", "TASK_UNAVAILABLE")
}
