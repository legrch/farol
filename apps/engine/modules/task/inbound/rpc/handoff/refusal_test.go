package handoff

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/invocation"
)

func TestFailuresKeepTheirCertainty(t *testing.T) {
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{capability.ErrHandoffHeld, "unknown", "TASK_OPERATION_IN_PROGRESS"},
		{handoffsvc.ErrRevision, "refused", "TASK_REVISION_CHANGED"},
		{handoffsvc.ErrDispatch, "refused", "TASK_DISPATCH_CHANGED"},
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
