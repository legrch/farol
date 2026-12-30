package process

import (
	"errors"
	"fmt"
	"testing"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestConnectorFailureMapsOnlyProcessFailures(t *testing.T) {
	raw := errors.New("raw")
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	if ConnectorFailure(nil) != nil || ConnectorFailure(raw) != raw || ConnectorFailure(denied) != error(denied) {
		t.Fatal("a non-process error was mapped")
	}
	got := ConnectorFailure(fmt.Errorf("wrapped: %w", &processdomain.Failure{Code: "PROCESS_NATIVE_REFUSED", NativeRefusalReason: "cwd_fence"}))
	var failure *Failure
	if !errors.As(got, &failure) || *failure != (Failure{Code: "PROCESS_NATIVE_REFUSED", Outcome: "refused", Retry: "never", NativeRefusalReason: "cwd_fence"}) {
		t.Fatal("process failure lost its meaning", got)
	}
	if !errors.As(ConnectorFailure(&processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true}), &failure) || failure.Outcome != "outcome_unknown" {
		t.Fatal("unknown became refused")
	}
}

func TestServiceFailureInvertsTheContractFailure(t *testing.T) {
	for _, contract := range []*Failure{
		{Code: "PROCESS_PREPARATION_UNKNOWN", Outcome: "outcome_unknown", Retry: "automatic"},
		{Code: "PROCESS_NATIVE_REFUSED", Outcome: "refused", Retry: "never", NativeRefusalReason: "cwd_fence"},
	} {
		var back *Failure
		if !errors.As(ConnectorFailure(ServiceFailure(contract)), &back) || back.Code != contract.Code || back.Outcome != contract.Outcome || back.NativeRefusalReason != contract.NativeRefusalReason {
			t.Fatal("contract failure did not survive the round trip", contract)
		}
	}
	raw := errors.New("raw")
	if ServiceFailure(raw) != raw || ServiceFailure(nil) != nil {
		t.Fatal("a non-contract error was mapped")
	}
}

func TestConnectorResultsMapTheirResponses(t *testing.T) {
	if out, err := ConnectorStart(&processsvc.StartResult{Response: &processsvc.DispatchResult{OperationID: "op", Handle: "h"}}, nil); err != nil || *out != (StartResponse{OperationID: "op", Handle: "h"}) {
		t.Fatal("start")
	}
	if out, err := ConnectorShell(&processsvc.ShellResult{Response: &processsvc.DispatchResult{OperationID: "op", Handle: "h"}}, nil); err != nil || out.Handle != "h" {
		t.Fatal("shell")
	}
	if out, err := ConnectorCancel(&processsvc.CancelResult{Response: &processsvc.StopResult{Status: processdomain.CancelStatusRequested}}, nil); err != nil || out.Status != CancelStatus(processdomain.CancelStatusRequested) {
		t.Fatal("cancel")
	}
	if out, err := ConnectorRead(&processsvc.ReadResult{Response: &processsvc.OutputResult{State: processdomain.Running}}, nil); err != nil || out.State != State(processdomain.Running) {
		t.Fatal("read")
	}
	var failure *Failure
	if out, err := ConnectorRead(nil, &processdomain.Failure{Code: "PROCESS_HANDLE_MISMATCH"}); out != nil || !errors.As(err, &failure) || failure.Outcome != "refused" {
		t.Fatal("read failure")
	}
}

// An absent result without an error, and a result that carries no response,
// both stay an absent response without an error.
func TestConnectorResultsKeepAbsentAnswersAbsent(t *testing.T) {
	for _, result := range []*processsvc.StartResult{nil, {}} {
		if out, err := ConnectorStart(result, nil); out != nil || err != nil {
			t.Fatal("start", out, err)
		}
	}
	for _, result := range []*processsvc.ShellResult{nil, {}} {
		if out, err := ConnectorShell(result, nil); out != nil || err != nil {
			t.Fatal("shell", out, err)
		}
	}
	for _, result := range []*processsvc.ReadResult{nil, {}} {
		if out, err := ConnectorRead(result, nil); out != nil || err != nil {
			t.Fatal("read", out, err)
		}
	}
	for _, result := range []*processsvc.CancelResult{nil, {}} {
		if out, err := ConnectorCancel(result, nil); out != nil || err != nil {
			t.Fatal("cancel", out, err)
		}
	}
}

func TestConnectorResultsCarryTheOperationsAnswer(t *testing.T) {
	start := &processsvc.DispatchResult{OperationID: "operation", Handle: "child"}
	want := StartResponse{OperationID: "operation", Handle: "child"}
	if out, err := ConnectorStart(&processsvc.StartResult{Response: start}, nil); err != nil || out == nil || *out != want {
		t.Fatal("start", out, err)
	}
	if out, err := ConnectorShell(&processsvc.ShellResult{Response: start}, nil); err != nil || out == nil || *out != want {
		t.Fatal("shell", out, err)
	}
	read := &processsvc.ReadResult{Response: &processsvc.OutputResult{State: processdomain.Running, Observation: processsvc.Observation{Handle: "child", StdoutNext: 5}}}
	if out, err := ConnectorRead(read, nil); err != nil || out == nil || out.Handle != "child" || out.State != Running || out.StdoutNext != 5 {
		t.Fatal("read", out, err)
	}
	cancel := &processsvc.CancelResult{Response: &processsvc.StopResult{Status: processdomain.CancelStatusRequested}}
	if out, err := ConnectorCancel(cancel, nil); err != nil || out == nil || out.Status != CancelRequested {
		t.Fatal("cancel", out, err)
	}
}
