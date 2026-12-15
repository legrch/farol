package connector

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

func TestProcessOutcomeKeepsClosedCodes(t *testing.T) {
	for name, tc := range map[string]struct {
		err                  error
		status, code, reason string
	}{
		"contract":      {&processct.Failure{Code: "PROCESS_HANDLE_MISMATCH", Outcome: "refused"}, "refused", "PROCESS_HANDLE_MISMATCH", ""},
		"contract-lost": {&processct.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Outcome: "outcome_unknown"}, "unknown", "PROCESS_OUTCOME_UNKNOWN", ""},
		"service":       {&processsvc.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: "bogus"}, "refused", "PROCESS_NATIVE_REFUSED", "unclassified"},
		"authority":     {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED", ""},
		"raw":           {errors.New("raw /private"), "unknown", "PROCESS_OUTCOME_UNKNOWN", ""},
	} {
		out, err := ProcessOutcome(nil, tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code || out.NativeRefusalReason != tc.reason {
			t.Fatal(name, out, err)
		}
	}
}

func TestProcessOffsetIsCanonicalAndBounded(t *testing.T) {
	for value, want := range map[string]bool{"0": true, "4194304": true, "4194305": false, "01": false, "-1": false, "": false} {
		if _, ok := ProcessOffset(value); ok != want {
			t.Fatal(value)
		}
	}
}

func TestProcessResultRefusesAMismatchedWindow(t *testing.T) {
	in := wire.ComputerConnectorProcessRead{Handle: "h", StdoutOffset: "0", StderrOffset: "0"}
	for name, out := range map[string]*processct.ReadResponse{
		"empty":       nil,
		"handle":      {Handle: "other"},
		"offset":      {Handle: "h", StdoutOffset: 1},
		"exited-live": {Handle: "h", State: processct.Terminal, RootState: processct.RootRunning, Supervisor: processct.SupervisorRunning},
	} {
		if result, err := ProcessResult(domain.Execution{}, in, out); result != nil || err == nil {
			t.Fatal(name)
		}
	}
}

func TestProcessMethodsNeedAProducer(t *testing.T) {
	if (Process{}).Methods() != nil {
		t.Fatal("methods without a producer")
	}
	calls := 0
	p := Process{Connector: func() *processsvc.Connector {
		calls++
		return processsvc.NewConnector(processsvc.ConnectorDependencies{})
	},
		Check: func(context.Context, domain.Execution) error { return nil },
		Select: func(context.Context, port.Execution, port.ShellInput) (port.Prepared, port.ObservationWorkspace, error) {
			return nil, nil, nil
		},
		Slot: nil}
	if p.Methods() != nil {
		t.Fatal("methods without a slot")
	}
	invalid, _ := desktop.InvalidRequest()
	for name, method := range map[string]string{"computer.process.start": "{", "computer.process.read": "{}", "computer.process.cancel": "[]"} {
		p.Slot = slotStub{}
		out, err := p.Methods()[name].Handle(context.Background(), desktop.Request{OperationID: "op", Body: []byte(method)})
		if err != nil || out.Status != invalid.Status || out.Code != invalid.Code || calls != 0 {
			t.Fatal(name, out, err)
		}
	}
}

type slotStub struct{}

func (slotStub) Host() port.ConnectorHost                        { return port.ConnectorHost{} }
func (slotStub) Publication() domain.Publication                 { return domain.Publication{} }
func (slotStub) Execution() domain.Execution                     { return domain.Execution{} }
func (slotStub) Binding() domain.Binding                         { return domain.Binding{} }
func (slotStub) Sealed() authority.Approval                      { return authority.Approval{} }
func (slotStub) Routed() bool                                    { return false }
func (slotStub) Ready() bool                                     { return false }
func (slotStub) Current(context.Context, func(bool) error) error { return nil }
func (slotStub) Admit(context.Context, authority.Capability) (port.Execution, error) {
	return nil, errors.New("unused")
}
