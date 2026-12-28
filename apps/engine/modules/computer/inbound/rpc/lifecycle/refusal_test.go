package lifecycle

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestARefusalKeepsItsStatusAndCode(t *testing.T) {
	disk := errors.New("disk")
	for _, row := range []struct {
		err          error
		status, code string
	}{
		{domain.ErrUnjoined, "refused", "COMPUTER_MCP_MEMBER_UNJOINED"},
		{domain.ErrStopping, "refused", "COMPUTER_MCP_STOPPING"},
		{domain.ErrOvertaken, "unknown", "COMPUTER_MCP_STOPPING"},
		{domain.ErrUpdating, "refused", "AUTHORITY_CHANGE_IN_PROGRESS"},
		{domain.ErrAbsent, "unavailable", "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		{domain.Doubtful(disk), "unknown", "COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"},
		{execution.ErrRelease, "unknown", "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED"},
		// A lock that could not be given up beside the refusal: not known.
		{errors.Join(execution.ErrActive, disk), "unknown", "COMPUTER_SUMMARY_PHASE_ACTIVE"},
	} {
		if out, err := refusal(row.err); err != nil || out.Status != row.status || out.Code != row.code || out.Data != nil {
			t.Error(row.err, out, err)
		}
	}
	if out, err := refusal(disk); out != nil || !errors.Is(err, disk) {
		t.Error(out, err)
	}
	if err := ended(new(int)); failure.Of(err) != failure.Refused {
		t.Error(err)
	}
}
