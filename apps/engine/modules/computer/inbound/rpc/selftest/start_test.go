package selftest

import (
	"errors"
	"slices"
	"testing"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
	"github.com/legrch/farol/pkg/envelope"
)

// unschematic is a report outside the wire schema.
const unschematic = "error <nil> COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)"

func TestStartOfAnOperationNeverSelectedIsRefused(t *testing.T) {
	r := &rig{selectErr: errors.New("not retained")}
	if got := r.call(t, "computer.selftest.start", envelope.Request{OperationID: testOperation, Body: startBody(t, "work")}); got != "refused COMPUTER_SELFTEST_UNAVAILABLE " {
		t.Fatal(got)
	}
	if !slices.Equal(r.calls, []string{"slot", "reserved work " + testOperation + " 3"}) {
		t.Fatal("calls", r.calls)
	}
}

// Start discloses only the durable parent's fresh read; a refused read is
// an unknown report, never the execution's own in-memory result.
func TestStartDisclosesOnlyTheDurableRead(t *testing.T) {
	r := &rig{execution: &selftestsvc.Execution{}, report: selftest.Report{Status: "partial", Steps: []selftest.Step{{Name: "scratch", Status: "pass", Operation: testOperation}}}}
	got := r.call(t, "computer.selftest.start", envelope.Request{OperationID: testOperation, Body: startBody(t, "work")})
	// The zero execution has the zero binding: a report outside the schema
	// is the store unavailable, returned as the handler's error.
	if got != unschematic || !slices.Equal(r.calls, []string{"slot", "reserved work " + testOperation + " 3", "observe"}) {
		t.Fatal(got, r.calls)
	}
	r = &rig{execution: &selftestsvc.Execution{}, observeErr: errors.New("read refused")}
	if got := r.call(t, "computer.selftest.start", envelope.Request{OperationID: testOperation, Body: startBody(t, "work")}); got != unschematic || r.observed[0] != r.execution.Binding() {
		t.Fatal(got)
	}
}
