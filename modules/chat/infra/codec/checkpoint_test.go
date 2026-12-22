package codec

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/domain/budget"
)

func goldenWindow() budget.Window {
	source := budget.SourceRef{Binding: budget.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", AccountID: "account", Provider: "provider", ModelID: "model", Effort: "high", CapabilityEpoch: "epoch"}, Revision: 1, FirstSequence: 2, LastSequence: 3, FirstEventID: "first", LastEventID: "last", SHA256: "sha"}
	turn := budget.Turn{SessionID: "session", TaskID: "task", ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TaskEpoch: 4, TurnGeneration: 5}
	return budget.Window{Source: source,
		Events:        []budget.Event{{ID: "event", Sequence: 6, Turn: turn, Kind: budget.Result, Text: "<text>", CallID: "call", ToolOperationID: "tool", Name: "name", Outcome: budget.Unknown}},
		Unresolved:    []budget.UnknownReference{{Turn: turn, CallID: "call", ToolOperationID: "tool", CallEventID: "called", ResultEventID: "event", Outcome: budget.Unknown}},
		Summary:       &budget.Summary{Source: source, PromptVersion: "prompt", Trust: budget.Untrusted, Text: "summary"},
		Usage:         budget.Metrics{Bytes: 7, CodePoints: 8, EstimatedTokens: 9},
		OmittedEvents: 10,
	}
}

const (
	sourceJSON  = `{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","AccountID":"account","Provider":"provider","ModelID":"model","Effort":"high","CapabilityEpoch":"epoch"},"Revision":1,"FirstSequence":2,"LastSequence":3,"FirstEventID":"first","LastEventID":"last","SHA256":"sha"}`
	turnJSON    = `{"SessionID":"session","TaskID":"task","ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TaskEpoch":4,"TurnGeneration":5}`
	summaryJSON = `{"Source":` + sourceJSON + `,"PromptVersion":"prompt","Trust":"untrusted-source-summary","Text":"summary"}`
	windowJSON  = `{"Source":` + sourceJSON + `,"Events":[{"ID":"event","Sequence":6,"Turn":` + turnJSON + `,"Kind":"function_result","Text":"\u003ctext\u003e","CallID":"call","ToolOperationID":"tool","Name":"name","Outcome":"UNKNOWN"}],"Unresolved":[{"Turn":` + turnJSON + `,"CallID":"call","ToolOperationID":"tool","CallEventID":"called","ResultEventID":"event","Outcome":"UNKNOWN"}],"Summary":` + summaryJSON + `,"Usage":{"Bytes":7,"CodePoints":8,"EstimatedTokens":9},"OmittedEvents":10}`
)

func TestCheckpointBytes(t *testing.T) {
	c := Checkpoint{}
	value := budget.Checkpoint{Version: 1, ID: "checkpoint", OperationID: "publish", Window: goldenWindow()}
	const want = `{"Version":1,"ID":"checkpoint","OperationID":"publish","Window":` + windowJSON + `}`
	raw, err := c.Encode(value)
	if err != nil || string(raw) != want {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
	read, err := c.Decode([]byte(want))
	if err != nil || !reflect.DeepEqual(read, value) {
		t.Fatalf("read %+v, %v", read, err)
	}
	for name, bad := range map[string]string{"unknown": `{"Grant":true,` + want[1:], "nested": `{"Window":{"Grant":true}}`, "two": want + want, "trailing": want + `x`, "empty": ``, "shape": `[]`} {
		if read, err := c.Decode([]byte(bad)); err == nil || !reflect.DeepEqual(read, budget.Checkpoint{}) {
			t.Errorf("%s accepted: %+v", name, read)
		}
	}
	if n := c.WindowSize(value.Window); n != len(windowJSON) {
		t.Fatal("window size", n, len(windowJSON))
	}
	if got := c.Summary(*value.Window.Summary); got != summaryJSON {
		t.Fatalf("changed bytes: %s", got)
	}
	const output = `{"source_outcome":"UNKNOWN","tool_operation_id":"tool","result_event_id":"event","original_turn":` + turnJSON + `,"original_text":"\u003ctext\u003e"}`
	if got := c.Output(value.Window.Events[0]); got != output {
		t.Fatalf("changed bytes: %s", got)
	}
}

func TestCheckpointArgumentsAreOneJSONValue(t *testing.T) {
	c := Checkpoint{}
	for _, valid := range []string{`{}`, `null`, `[]`, `"x"`, `1`, ` {"a":1} `} {
		if !c.ValidArguments(valid) {
			t.Errorf("%q refused", valid)
		}
	}
	for _, invalid := range []string{``, `{`, `{}{}`, `{"a":}`, `text`} {
		if c.ValidArguments(invalid) {
			t.Errorf("%q accepted", invalid)
		}
	}
}

func TestHistoryBytes(t *testing.T) {
	output := "output"
	empty := ""
	body := capability.HistoryBody{Model: "model", Store: true, Input: []capability.HistoryItem{
		{Type: "type", Role: "role", Content: []capability.HistoryText{{Type: "kind", Text: "text"}}, CallID: "call", Name: "name", Arguments: "{}", Output: &output},
		{Type: "bare", Content: []capability.HistoryText{}},
		{Type: "empty", Output: &empty},
	}}
	const want = `{"model":"model","input":[{"type":"type","role":"role","content":[{"type":"kind","text":"text"}],"call_id":"call","name":"name","arguments":"{}","output":"output"},{"type":"bare"},{"type":"empty","output":""}],"store":true}`
	if raw, err := (Checkpoint{}).History(body); err != nil || string(raw) != want {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
	for want, body := range map[string]capability.HistoryBody{`{"model":"","input":null,"store":false}`: {}, `{"model":"","input":[],"store":false}`: {Input: []capability.HistoryItem{}}} {
		if raw, err := (Checkpoint{}).History(body); err != nil || string(raw) != want {
			t.Fatalf("changed bytes: %v\n got %s", err, raw)
		}
	}
}

func TestPlanBytes(t *testing.T) {
	c := Checkpoint{}
	full := func(kind string) capability.PlanItem {
		return capability.PlanItem{Kind: kind, Role: "role", Content: "content", CallID: "call", Name: "name", Arguments: "arguments"}
	}
	items := []capability.PlanItem{full("message"), full("function_call"), full("function_call_output")}
	const flat = `"Role":"role","Content":"content","CallID":"call","Name":"name","Arguments":"arguments"}`
	const input = `[{"Kind":"message",` + flat + `,{"Kind":"function_call",` + flat + `,{"Kind":"function_call_output",` + flat + `]`
	if raw, err := c.PlanItems(items); err != nil || string(raw) != input {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
	const request = `{"model":"model","input":[{"type":"message","role":"role","content":"content"},{"type":"function_call","call_id":"call","name":"name","arguments":"arguments"},{"type":"function_call_output","call_id":"call","output":"content"}],"store":false,"stream":true,"reasoning":{"effort":"low"}}`
	if raw, err := c.PlanRequest("model", "low", items); err != nil || string(raw) != request {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
	const none = `{"model":"m","input":[],"store":false,"stream":true,"reasoning":{"effort":"none"}}`
	if raw, err := c.PlanRequest("m", "none", []capability.PlanItem{}); err != nil || string(raw) != none {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
	if raw, err := c.PlanRequest("model", "low", []capability.PlanItem{full("other")}); err == nil || raw != nil {
		t.Fatalf("unknown item written: %s", raw)
	}
	receipt := capability.PlanReceipt{CheckpointID: "checkpoint", OperationID: "publish", Source: goldenWindow().Source,
		Policy:    budget.Policy{Limit: budget.Metrics{Bytes: 1, CodePoints: 2, EstimatedTokens: 3}, Reserve: budget.Metrics{Bytes: 4, CodePoints: 5, EstimatedTokens: 6}},
		InputHash: "input", ProviderHash: "provider", IdentityHash: "identity",
		Usage: budget.Metrics{Bytes: 7, CodePoints: 8, EstimatedTokens: 9}, InputUsage: budget.Metrics{Bytes: 10, CodePoints: 11, EstimatedTokens: 12}, EstimatedTokens: 13, TokenLimit: 14}
	const identity = `{"CheckpointID":"checkpoint","OperationID":"publish","Source":` + sourceJSON + `,"Policy":{"Limit":{"Bytes":1,"CodePoints":2,"EstimatedTokens":3},"Reserve":{"Bytes":4,"CodePoints":5,"EstimatedTokens":6}},"InputHash":"input","ProviderHash":"provider","IdentityHash":"identity","Usage":{"Bytes":7,"CodePoints":8,"EstimatedTokens":9},"InputUsage":{"Bytes":10,"CodePoints":11,"EstimatedTokens":12},"EstimatedTokens":13,"TokenLimit":14}`
	if raw := c.PlanIdentity(receipt); string(raw) != identity {
		t.Fatalf("changed bytes: %s", raw)
	}
}
