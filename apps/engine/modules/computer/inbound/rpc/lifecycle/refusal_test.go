package lifecycle

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/envelope"
)

func TestARefusalKeepsItsStatusAndCode(t *testing.T) {
	disk := errors.New("disk")
	for _, row := range []struct {
		err          error
		status, code string
	}{
		{lifecycle.ErrUnjoined, "refused", "COMPUTER_MCP_MEMBER_UNJOINED"},
		{lifecycle.ErrStopping, "refused", "COMPUTER_MCP_STOPPING"},
		{lifecycle.ErrOvertaken, "unknown", "COMPUTER_MCP_STOPPING"},
		{lifecycle.ErrAbsent, "unavailable", "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		{lifecycle.Doubtful(disk), "unknown", "COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"},
		{fence.ErrRelease, "unknown", "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED"},
		// A lock that could not be given up beside the refusal: not known.
		{errors.Join(fence.ErrActive, disk), "unknown", "COMPUTER_SUMMARY_PHASE_ACTIVE"},
	} {
		if out, err := envelope.Refusal(row.err); err != nil || out.Status != row.status || out.Code != row.code || out.Data != nil {
			t.Error(row.err, out, err)
		}
	}
	if out, err := envelope.Refusal(disk); out != nil || !errors.Is(err, disk) {
		t.Error(out, err)
	}
	if err := ended(new(int)); failure.Of(err) != failure.Refused {
		t.Error(err)
	}
}
