// Package selftest is the Computer desktop adapter for the connector
// self-test: the six host-pipe methods that list, mark, reserve, start and
// observe one self-test of the current connector slot. The self-test service
// decides every step; the adapter parses the request, selects the slot once
// per request and shapes the outcome. Each action lives in its own file;
// this file names the methods and their shared refusals.
package selftest

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Slot is the self-test operations of the one connector slot a request was
// selected on. Each is read when the request reaches it.
type Slot struct {
	// Markers and History list the workspace's self-test markers and
	// durable parents under the slot's read lease.
	Markers func(ctx context.Context, workspace string) ([]repo.SelfTestMarkerHistoryEntry, error)
	History func(ctx context.Context, workspace string) ([]repo.SelfTestHistoryEntry, error)
	// Select retains the original durable parent of operation; Reserved
	// returns only the parent this process's original selection retained.
	Select   func(ctx context.Context, workspace, operation string, publication domain.Publication) (*selftestsvc.Execution, error)
	Reserved func(workspace, operation string, publication domain.Publication) (*selftestsvc.Execution, error)
	// Observe reads the durable parent of binding.
	Observe func(ctx context.Context, binding state.SelfTestBinding) (selftestsvc.Report, error)
	// MarkerRepository is the store's marker repository, nil when it has
	// none.
	MarkerRepository func() repo.SelfTestMarkerRepository
	// Owner is the root's identity an observed selection is bound to.
	Owner func() selftestsvc.Owner
}

// SelfTest is the six self-test methods.
type SelfTest struct {
	// Slot selects the current self-test slot; it is called once per
	// well-formed request, before any other operation.
	Slot func(context.Context) (*Slot, error)
}

// unavailable is the outcome of a missing slot, store or disclosure.
func unavailable() (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "unavailable", Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}, nil
}

// refused is the outcome of a selection the self-test service refused.
func refused() (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: "COMPUTER_SELFTEST_UNAVAILABLE"}, nil
}

// parse decodes body as the wire type name into v when the request carries
// an operation ID exactly when effect is set.
func parse(r envelope.Request, effect bool, name string, v any) bool {
	return (r.OperationID != "") == effect && ipc.ValidateJSON(r.Body) == nil && wire.Validate(name, r.Body) == nil && json.Unmarshal(r.Body, v) == nil
}

// Methods names the six self-test methods. Each is concurrent; a request is
// validated before its slot is selected, and every effect stays with the
// self-test service.
func (a SelfTest) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"computer.selftest.marker.history": {Concurrent: true, Handle: a.markerHistory},
		"computer.selftest.marker.begin":   {Concurrent: true, Handle: a.markerBegin},
		"computer.selftest.history":        {Concurrent: true, Handle: a.history},
		"computer.selftest.reserve":        {Concurrent: true, Handle: a.reserve},
		"computer.selftest.start":          {Concurrent: true, Handle: a.start},
		"computer.selftest.observe":        {Concurrent: true, Handle: a.observe},
	}
}
