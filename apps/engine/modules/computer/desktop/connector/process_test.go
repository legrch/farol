package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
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

// Each case starts from a running window that ProcessResult accepts and
// changes only the handle, one offset or one lifecycle fact.
func TestProcessResultRefusesAMismatchedWindow(t *testing.T) {
	execution := domain.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "2"}
	request := func() wire.ComputerConnectorProcessRead {
		return wire.ComputerConnectorProcessRead{Execution: ExecutionToWire(execution), CallId: "call", OperationId: "operation", Handle: "h", StdoutOffset: "0", StderrOffset: "0"}
	}
	response := func() *processct.ReadResponse {
		return &processct.ReadResponse{Handle: "h", State: processct.Running, RootState: processct.RootRunning, Supervisor: processct.SupervisorRunning,
			GroupCleanup: processct.CleanupPending, DescendantCleanup: processct.CleanupPending, StdoutBase64: "b3V0", StdoutNext: 3, StdoutBytes: 3}
	}
	if result, err := ProcessResult(execution, request(), response()); err != nil || result == nil || result.Handle != "h" || result.StdoutNext != "3" {
		t.Fatal("valid running window refused", result, err)
	}
	for name, tc := range map[string]struct {
		request func(*wire.ComputerConnectorProcessRead)
		out     func(*processct.ReadResponse) *processct.ReadResponse
	}{
		"empty":         {out: func(*processct.ReadResponse) *processct.ReadResponse { return nil }},
		"handle":        {out: func(o *processct.ReadResponse) *processct.ReadResponse { o.Handle = "other"; return o }},
		"stdout-offset": {request: func(in *wire.ComputerConnectorProcessRead) { in.StdoutOffset = "1" }},
		"stderr-offset": {request: func(in *wire.ComputerConnectorProcessRead) { in.StderrOffset = "1" }},
		"waited-live":   {out: func(o *processct.ReadResponse) *processct.ReadResponse { o.RootWaited = true; return o }},
	} {
		in, out := request(), response()
		if tc.request != nil {
			tc.request(&in)
		}
		if tc.out != nil {
			out = tc.out(out)
		}
		if result, err := ProcessResult(execution, in, out); result != nil || err == nil {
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
		Select: func(context.Context, capability.Execution, client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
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

func (slotStub) Host() repo.ConnectorHost                        { return repo.ConnectorHost{} }
func (slotStub) Publication() domain.Publication                 { return domain.Publication{} }
func (slotStub) Execution() domain.Execution                     { return domain.Execution{} }
func (slotStub) Binding() domain.Binding                         { return domain.Binding{} }
func (slotStub) Sealed() authority.Approval                      { return authority.Approval{} }
func (slotStub) Routed() bool                                    { return false }
func (slotStub) Ready() bool                                     { return false }
func (slotStub) Current(context.Context, func(bool) error) error { return nil }
func (slotStub) Admit(context.Context, authority.Capability) (capability.Execution, error) {
	return nil, errors.New("unused")
}

func TestDrainAndShellWithoutAProducer(t *testing.T) {
	var missing *Connector
	if err := missing.DrainProcesses(context.Background()); err != nil || SelectShell(nil) != nil {
		t.Fatal("a composition without a ledger drained", err)
	}
	if d := (&Connector{}).processDependencies(); d.Ledger != nil || d.Claim != nil || d.Valid == nil {
		t.Fatal(d)
	}
	refusal := SelectShell(func(context.Context, capability.Execution, client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, &processct.Failure{Code: "SHELL_LAUNCH_METADATA_INVALID", Outcome: "refused", Retry: "never"}
	})
	_, _, err := refusal(context.Background(), nil, client.ShellInput{})
	var failure *processsvc.Failure
	if !errors.As(err, &failure) || failure.Code != "SHELL_LAUNCH_METADATA_INVALID" {
		t.Fatal("producer refusal", err)
	}
	var retired *mutationct.Failure
	if !errors.As(processRetirement(), &retired) || retired.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || retired.Source != "operation-store" || retired.Retry != "never" {
		t.Fatal("retirement refusal", processRetirement())
	}
}

func TestDrainRefusesAnUnreadableLedger(t *testing.T) {
	d := connectorDependencies(t)
	writer := Writer{}
	d.Writer = func() Writer { return writer }
	c, err := New(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DrainProcesses(context.Background()); err != nil {
		t.Fatal("nothing to drain", err)
	}
	writer.Records = connectorRecords{}
	var failure *mutationct.Failure
	if err := c.DrainProcesses(context.Background()); !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("an unreadable ledger was reported drained", err)
	}
}

type observedFake struct {
	processsvc.ObservationWorkspace
	original processsvc.ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := Observer(func(original processsvc.ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe(processsvc.Seal{WorkspaceID: "work", Root: "/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) {
		t.Fatal(got, err)
	}
}
