//go:build darwin || linux

package launch

import (
	"errors"
	"testing"

	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Every failure these calls can meet keeps its status and code through the
// method, whichever owner answers it.
func TestEveryRefusalKeepsItsStatusAndCode(t *testing.T) {
	disk := errors.New("disk")
	for _, row := range []struct {
		err  error
		want string
	}{
		{domain.ErrAbsent, "unavailable COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		{execution.ErrBusy, "refused EXECUTION_FENCE_ACTIVE_COMPUTER_WORK"},
		// A lock that could not be given up beside the refusal: not known.
		{errors.Join(execution.ErrBusy, disk), "unknown EXECUTION_FENCE_ACTIVE_COMPUTER_WORK"},
		{execution.ErrHeld, "refused EXECUTION_FENCE_MUTATION_HELD"},
		{execution.ErrRoot, "refused EXECUTION_FENCE_ROOT_NOT_ABSOLUTE"},
		{execution.ErrUnsafe, "refused COMPUTER_EXECUTION_FENCE_ROOT_UNSAFE"},
		{execution.ErrLock, "refused EXECUTION_FENCE_LOCK_UNSAFE"},
		{execution.ErrSupport, "refused EXECUTION_FENCE_LOCK_UNSUPPORTED"},
		{execution.ErrShell, "refused EXECUTION_FENCE_UNVERIFIED_SHELL"},
		{execution.ErrRecord, "refused EXECUTION_FENCE_RECORD_INVALID"},
		{execution.ErrActive, "refused COMPUTER_SUMMARY_PHASE_ACTIVE"},
		{execution.ErrUnread, "refused COMPUTER_EXECUTION_FENCE_UNREADABLE"},
		{execution.ErrUnsettled, "refused UPDATE_WORK_PENDING"},
		{execution.ErrRecords, "unavailable COMPUTER_MUTATION_STORE_UNAVAILABLE"},
		{execution.ErrRelease, "unknown COMPUTER_EXECUTION_FENCE_RELEASE_FAILED"},
		{execution.Refused(disk), "refused EXECUTION_FENCE_UNAVAILABLE"},
		{execution.Doubtful(disk), "unknown EXECUTION_FENCE_UNCONFIRMED"},
		{domain.ErrRoot, "refused COMPUTER_MCP_LIFECYCLE_ROOT_INVALID"},
		{domain.ErrUnsafe, "refused COMPUTER_MCP_LIFECYCLE_ROOT_UNSAFE"},
		{domain.ErrSupport, "refused COMPUTER_MCP_LIFECYCLE_UNSUPPORTED"},
		{domain.ErrLock, "refused COMPUTER_MCP_LIFECYCLE_LOCK_UNSAFE"},
		{domain.ErrMarker, "refused COMPUTER_MCP_LIFECYCLE_MARKER_UNSAFE"},
		{domain.Refused(disk), "refused COMPUTER_MCP_LIFECYCLE_UNAVAILABLE"},
		{domain.Doubtful(disk), "unknown COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"},
	} {
		for name, o := range map[string]*owners{
			"computer.launch.observe": {observe: row.err},
			"computer.launch.drain":   {drain: row.err},
			"computer.launch.release": {release: row.err},
		} {
			if got, data := ask(t, faked(t, o), name); got != row.want || data != "" {
				t.Fatal(name, got, row.want)
			}
		}
		if got, _ := ask(t, faked(t, &owners{proof: row.err}), "computer.launch.observe"); got != row.want {
			t.Fatal("proof", got, row.want)
		}
	}
	// Any other error stays one: the outcome is not known.
	for name, method := range faked(t, &owners{observe: disk, drain: disk, release: disk}) {
		if out, err := method.Handle(ctx, request(name, "{}")); out != nil || !errors.Is(err, disk) {
			t.Fatal(name, out, err)
		}
	}
}
