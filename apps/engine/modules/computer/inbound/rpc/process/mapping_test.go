package process

import (
	"encoding/json"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func TestOffsetIsCanonicalAndBounded(t *testing.T) {
	for value, want := range map[string]bool{
		"0":                true,
		"4194304":          true,
		"4194305":          true,
		"9007199254740992": false,
		"01":               false,
		"-1":               false,
		"":                 false,
	} {
		if _, ok := offset(value); ok != want {
			t.Fatal(value)
		}
	}
}

func window() (*computerv1.ConnectorProcessRead, *process.Reading) {
	return &computerv1.ConnectorProcessRead{
			CallId:       "call",
			OperationId:  "operation",
			Handle:       "h",
			StdoutOffset: "0",
			StderrOffset: "0",
		},
		&process.Reading{
			State: process.Running,
			Observation: process.Observation{
				Handle:            "h",
				Root:              process.RootRunning,
				Supervisor:        process.SupervisorRunning,
				GroupCleanup:      process.CleanupPending,
				DescendantCleanup: process.CleanupPending,
				Stdout:            []byte("out"),
				StdoutNext:        3,
				StdoutBytes:       3,
			},
		}
}

// Each case starts from a running window that ProcessResult accepts and
// changes only the handle, one offset or one bounded value.
func TestProcessResultRefusesAMismatchedWindow(t *testing.T) {
	in, out := window()
	if result, err := ProcessResult(slotStub{}.Execution(), in, out); err != nil || result == nil || result.Handle != "h" || result.StdoutNext != 3 {
		t.Fatal("valid running window refused", result, err)
	}
	for name, tc := range map[string]struct {
		request func(*computerv1.ConnectorProcessRead)
		out     func(*process.Reading) *process.Reading
	}{
		"empty":         {out: func(*process.Reading) *process.Reading { return nil }},
		"handle":        {out: func(o *process.Reading) *process.Reading { o.Observation.Handle = "other"; return o }},
		"stdout-offset": {request: func(in *computerv1.ConnectorProcessRead) { in.StdoutOffset = "1" }},
		"stderr-offset": {request: func(in *computerv1.ConnectorProcessRead) { in.StderrOffset = "1" }},
		"exit-code": {out: func(o *process.Reading) *process.Reading {
			code := 256
			o.Observation.ExitCode = &code
			return o
		}},
		"exit-signal": {out: func(o *process.Reading) *process.Reading { o.Observation.ExitSignal = 129; return o }},
	} {
		in, out := window()
		if tc.request != nil {
			tc.request(in)
		}
		if tc.out != nil {
			out = tc.out(out)
		}
		if result, err := ProcessResult(slotStub{}.Execution(), in, out); result != nil || err == nil {
			t.Fatal(name)
		}
	}
}

func TestEveryAnswerKeepsItsSpelling(t *testing.T) {
	spelled := func(out proto.Message) string {
		data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(out)
		if err == nil {
			data, err = json.Marshal(json.RawMessage(data))
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	const execution = `"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"2"},`
	held := executionMessage(slotStub{}.Execution())
	started := &computerv1.ConnectorProcessStarted{
		Execution:   held,
		CallId:      "call",
		OperationId: "operation",
		Handle:      "h",
	}
	if got := spelled(started); got != `{`+execution+`"callId":"call","operationId":"operation","handle":"h"}` {
		t.Fatal(got)
	}
	cancelled := &computerv1.ConnectorProcessCancelled{
		Execution:         held,
		CallId:            "call",
		OperationId:       "operation",
		Handle:            "h",
		CancelOperationId: "cancel",
		Status:            "requested",
	}
	if got := spelled(cancelled); got != `{`+execution+`"callId":"call","operationId":"operation","handle":"h","cancelOperationId":"cancel","status":"requested"}` {
		t.Fatal(got)
	}
	in, out := window()
	running, err := ProcessResult(slotStub{}.Execution(), in, out)
	if err != nil {
		t.Fatal(err)
	}
	const head = `{` + execution + `"callId":"call","operationId":"operation","handle":"h",`
	if got := spelled(running); got != head+`"state":"running","supervisorState":"running","rootState":"running","rootWaited":false,"exitSignal":0,"groupCleanup":"pending","descendantCleanup":"pending",`+
		`"stdoutBase64":"b3V0","stderrBase64":"","stdoutOffset":"0","stderrOffset":"0","stdoutNext":"3","stderrNext":"0","stdoutBytes":"3","stderrBytes":"0",`+
		`"outputLimitReached":false,"outputDrained":false,"cancelRequested":false,"timedOut":false,"authorityLost":false}` {
		t.Fatal(got)
	}
	code := 0
	out.State, out.Observation.Root, out.Observation.Supervisor, out.Observation.Waited, out.Observation.ExitCode = process.Terminal, process.RootExited, process.SupervisorExited, true, &code
	out.Observation.GroupCleanup, out.Observation.DescendantCleanup, out.Observation.OutputDrained, out.Observation.EndedLeftRunning = process.CleanupConfirmed, process.CleanupConfirmed, true, true
	ended, err := ProcessResult(slotStub{}.Execution(), in, out)
	if err != nil {
		t.Fatal(err)
	}
	if got := spelled(ended); got != head+`"state":"terminal","supervisorState":"exited","rootState":"exited","rootWaited":true,"exitCode":0,"exitSignal":0,"groupCleanup":"confirmed","descendantCleanup":"confirmed",`+
		`"stdoutBase64":"b3V0","stderrBase64":"","stdoutOffset":"0","stderrOffset":"0","stdoutNext":"3","stderrNext":"0","stdoutBytes":"3","stderrBytes":"0",`+
		`"outputLimitReached":false,"outputDrained":true,"cancelRequested":false,"timedOut":false,"authorityLost":false,"endedLeftRunning":true}` {
		t.Fatal(got)
	}
}
