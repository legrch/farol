package budget_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	cb "github.com/legrch/farol/modules/chat/domain/budget"
)

func TestAllBudgetDimensionsAndReservationsAreEnforced(t *testing.T) {
	s := sourceFixture(1)
	ref := sourceReference(t, s)
	all := selectWindow(t, s, roomy())
	usage := all.Usage
	for _, dimension := range []string{"bytes", "codepoints", "tokens"} {
		t.Run(dimension, func(t *testing.T) {
			p := roomy()
			switch dimension {
			case "bytes":
				p.Limit.Bytes = usage.Bytes + 11
				p.Reserve.Bytes = 11
			case "codepoints":
				p.Limit.CodePoints = usage.CodePoints + 11
				p.Reserve.CodePoints = 11
			case "tokens":
				p.Limit.EstimatedTokens = usage.EstimatedTokens + 11
				p.Reserve.EstimatedTokens = 11
			}
			w, err := cb.Select(s, ref, p, runeEstimate{})
			if err != nil || !reflect.DeepEqual(w.Events, all.Events) {
				t.Fatalf("exact budget failed: %v", err)
			}
			switch dimension {
			case "bytes":
				p.Reserve.Bytes++
			case "codepoints":
				p.Reserve.CodePoints++
			case "tokens":
				p.Reserve.EstimatedTokens++
			}
			_, err = cb.Select(s, ref, p, runeEstimate{})
			if !errors.Is(err, cb.RequiredTooLarge) {
				t.Fatalf("required overflow got %v", err)
			}
		})
	}
	for _, p := range []cb.Policy{{}, {Limit: cb.Metrics{1, 1, 1}, Reserve: cb.Metrics{1, 0, 0}}, {Limit: cb.Metrics{cb.MaxWindowBytes + 1, 10, 10}}, {Limit: cb.Metrics{10, 10, 10}, Reserve: cb.Metrics{-1, 0, 0}}} {
		if _, err := cb.Select(s, ref, p, runeEstimate{}); !errors.Is(err, cb.Invalid) {
			t.Fatalf("invalid policy got %v", err)
		}
	}
	for _, e := range []cb.Estimator{badEstimate{err: errors.New("estimator unavailable")}, badEstimate{n: -1}, badEstimate{n: cb.MaxSourceBytes + 1}} {
		if _, err := cb.Select(s, ref, roomy(), e); !errors.Is(err, cb.EstimateFailed) {
			t.Fatalf("estimator failure got %v", err)
		}
	}
}

func TestSummaryRejectsMalformedUTF8(t *testing.T) {
	s := sourceFixture(3)
	w := selectWindow(t, s, roomy())
	summary := cb.Summary{Source: w.Source, PromptVersion: "summary-v1", Trust: cb.Untrusted, Text: string([]byte{0xff})}
	if _, err := cb.WithSummary(w, summary, roomy(), runeEstimate{}); !errors.Is(err, cb.Invalid) {
		t.Fatalf("malformed summary got %v, want %v", err, cb.Invalid)
	}
}

// The bytes a source reference is hashed over, and the stored checkpoint.
func TestSourceAndCheckpointGoldenBytes(t *testing.T) {
	const odd = "a<b>&c\u2028ж"
	binding := cb.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", AccountID: "account", Provider: "farol", ModelID: "model", Effort: "high", CapabilityEpoch: "epoch"}
	turn := cb.Turn{SessionID: "session", TaskID: "task", ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TaskEpoch: 9007199254740993, TurnGeneration: 18446744073709551615}
	events := []cb.Event{
		{ID: "instruction", Sequence: 1, Kind: cb.Instruction, Text: odd},
		{ID: "user", Sequence: 2, Turn: turn, Kind: cb.User, Text: odd},
		{ID: "call", Sequence: 3, Turn: turn, Kind: cb.Call, CallID: "call-1", ToolOperationID: "tool-1", Name: "read", Text: `{"path":"<&>"}`},
		{ID: "result", Sequence: 4, Turn: turn, Kind: cb.Result, CallID: "call-1", ToolOperationID: "tool-1", Outcome: cb.Unknown},
		{ID: "answer", Sequence: 5, Turn: turn, Kind: cb.Assistant},
	}
	source := cb.Source{Binding: binding, Revision: 9007199254740993, Events: events}
	const wantSource = `{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","AccountID":"account","Provider":"farol","ModelID":"model","Effort":"high","CapabilityEpoch":"epoch"},"Revision":9007199254740993,"Events":[{"ID":"instruction","Sequence":1,"Turn":{"SessionID":"","TaskID":"","ParticipantID":"","TurnID":"","OperationID":"","TaskEpoch":0,"TurnGeneration":0},"Kind":"instruction","Text":"a\u003cb\u003e\u0026c\u2028ж","CallID":"","ToolOperationID":"","Name":"","Outcome":""},{"ID":"user","Sequence":2,"Turn":{"SessionID":"session","TaskID":"task","ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TaskEpoch":9007199254740993,"TurnGeneration":18446744073709551615},"Kind":"user","Text":"a\u003cb\u003e\u0026c\u2028ж","CallID":"","ToolOperationID":"","Name":"","Outcome":""},{"ID":"call","Sequence":3,"Turn":{"SessionID":"session","TaskID":"task","ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TaskEpoch":9007199254740993,"TurnGeneration":18446744073709551615},"Kind":"function_call","Text":"{\"path\":\"\u003c\u0026\u003e\"}","CallID":"call-1","ToolOperationID":"tool-1","Name":"read","Outcome":""},{"ID":"result","Sequence":4,"Turn":{"SessionID":"session","TaskID":"task","ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TaskEpoch":9007199254740993,"TurnGeneration":18446744073709551615},"Kind":"function_result","Text":"","CallID":"call-1","ToolOperationID":"tool-1","Name":"","Outcome":"UNKNOWN"},{"ID":"answer","Sequence":5,"Turn":{"SessionID":"session","TaskID":"task","ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TaskEpoch":9007199254740993,"TurnGeneration":18446744073709551615},"Kind":"assistant","Text":"","CallID":"","ToolOperationID":"","Name":"","Outcome":""}]}`
	got, err := cb.CanonicalSource(source)
	if err != nil || string(got) != wantSource {
		t.Errorf("changed bytes: Source %s %v", got, err)
	}
	var readSource cb.Source
	if err := json.Unmarshal([]byte(wantSource), &readSource); err != nil || !reflect.DeepEqual(readSource, source) {
		t.Error("source no longer reads", err)
	}
	ref := cb.SourceRef{Binding: binding, Revision: 7, FirstSequence: 1, LastSequence: 5, FirstEventID: "instruction", LastEventID: "answer", SHA256: "digest"}
	for _, tc := range []struct {
		name  string
		value cb.Checkpoint
		want  string
	}{
		{"CheckpointZero", cb.Checkpoint{}, `{"Version":0,"ID":"","OperationID":"","Window":{"Source":{"Binding":{"ProfileID":"","BackendGeneration":"","OwnerID":"","AccountID":"","Provider":"","ModelID":"","Effort":"","CapabilityEpoch":""},"Revision":0,"FirstSequence":0,"LastSequence":0,"FirstEventID":"","LastEventID":"","SHA256":""},"Events":null,"Unresolved":null,"Summary":null,"Usage":{"Bytes":0,"CodePoints":0,"EstimatedTokens":0},"OmittedEvents":0}}`},
		{"CheckpointFull", cb.Checkpoint{Version: 1, ID: "checkpoint", OperationID: "operation", Window: cb.Window{Source: ref, Events: events[3:4], Unresolved: []cb.UnknownReference{{Turn: turn, CallID: "call-1", ToolOperationID: "tool-1", CallEventID: "call", ResultEventID: "result", Outcome: cb.Unknown}}, Summary: &cb.Summary{Source: ref, PromptVersion: "summary-v1", Trust: cb.Untrusted, Text: odd}, Usage: cb.Metrics{Bytes: 3, CodePoints: 2, EstimatedTokens: 1}, OmittedEvents: 4}}, `{"Version":1,"ID":"checkpoint","OperationID":"operation","Window":{"Source":{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","AccountID":"account","Provider":"farol","ModelID":"model","Effort":"high","CapabilityEpoch":"epoch"},"Revision":7,"FirstSequence":1,"LastSequence":5,"FirstEventID":"instruction","LastEventID":"answer","SHA256":"digest"},"Events":[{"ID":"result","Sequence":4,"Turn":{"SessionID":"session","TaskID":"task","ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TaskEpoch":9007199254740993,"TurnGeneration":18446744073709551615},"Kind":"function_result","Text":"","CallID":"call-1","ToolOperationID":"tool-1","Name":"","Outcome":"UNKNOWN"}],"Unresolved":[{"Turn":{"SessionID":"session","TaskID":"task","ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TaskEpoch":9007199254740993,"TurnGeneration":18446744073709551615},"CallID":"call-1","ToolOperationID":"tool-1","CallEventID":"call","ResultEventID":"result","Outcome":"UNKNOWN"}],"Summary":{"Source":{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","AccountID":"account","Provider":"farol","ModelID":"model","Effort":"high","CapabilityEpoch":"epoch"},"Revision":7,"FirstSequence":1,"LastSequence":5,"FirstEventID":"instruction","LastEventID":"answer","SHA256":"digest"},"PromptVersion":"summary-v1","Trust":"untrusted-source-summary","Text":"a\u003cb\u003e\u0026c\u2028ж"},"Usage":{"Bytes":3,"CodePoints":2,"EstimatedTokens":1},"OmittedEvents":4}}`},
		{"CheckpointEmpty", cb.Checkpoint{Version: 1, ID: "checkpoint", OperationID: "operation", Window: cb.Window{Source: ref, Events: []cb.Event{}, Unresolved: []cb.UnknownReference{}}}, `{"Version":1,"ID":"checkpoint","OperationID":"operation","Window":{"Source":{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","AccountID":"account","Provider":"farol","ModelID":"model","Effort":"high","CapabilityEpoch":"epoch"},"Revision":7,"FirstSequence":1,"LastSequence":5,"FirstEventID":"instruction","LastEventID":"answer","SHA256":"digest"},"Events":[],"Unresolved":[],"Summary":null,"Usage":{"Bytes":0,"CodePoints":0,"EstimatedTokens":0},"OmittedEvents":0}}`},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read cb.Checkpoint
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
