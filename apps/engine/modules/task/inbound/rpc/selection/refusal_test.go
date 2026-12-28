package selection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	"github.com/legrch/farol/pkg/invocation"
)

func TestARefusalKeepsUncertaintyAndSanitizes(t *testing.T) {
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{task.ErrIdentity, "refused", "TASK_IDENTITY_MISMATCH"},
		{task.ErrState, "refused", "TASK_STATE_REFUSED"},
		{task.ErrInvalid, "refused", "TASK_INPUT_INVALID"},
		{task.ErrUnavailable, "unavailable", "TASK_UNAVAILABLE"},
		{task.ErrUnsupported, "unavailable", "TASK_UNAVAILABLE"},
		{context.Canceled, "unknown", "TASK_REQUEST_CANCELLED"},
		{context.DeadlineExceeded, "unknown", "TASK_REQUEST_CANCELLED"},
		{task.ErrUnknown, "unknown", "TASK_OBSERVATION_UNKNOWN"},
		// The method has run, so its answer that breaks the wire is no refusal.
		{invocation.ErrAnswer, "unknown", "TASK_OBSERVATION_UNKNOWN"},
		{errors.New("other"), "unknown", "TASK_OBSERVATION_UNKNOWN"},
		{&thread.Failure{Code: "private provider detail"}, "unknown", "TASK_OBSERVATION_UNKNOWN"},
		{&thread.Failure{Code: "TASK_STATE_REFUSED"}, "refused", "TASK_STATE_REFUSED"},
	} {
		out, err := refusal(c.err)
		if err != nil || out.Status != c.status || out.Code != c.code || len(out.Data) != 0 {
			t.Fatal("wire outcome crossed", c.err, out, err)
		}
	}
}
