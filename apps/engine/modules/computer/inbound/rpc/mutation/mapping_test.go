package mutation

import (
	"encoding/json"
	"strings"
	"testing"

	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// spelled is an answer as it leaves.
func spelled(t *testing.T, out *computerv1.ConnectorMutationResponse) string {
	t.Helper()
	data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(out)
	if err == nil {
		data, err = json.Marshal(json.RawMessage(data))
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

var (
	before = strings.Repeat("a", 64)
	after  = strings.Repeat("b", 64)
)

func stored(kind string) *mutationct.ConnectorResponse {
	return &mutationct.ConnectorResponse{OperationID: "operation", WorkspaceID: "work", RelativePath: "note.md", ComputerGeneration: 3,
		Origin: mutationct.ConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 4,
			SessionID: "session", TaskID: "task", ParticipantID: "participant", TurnID: "turn", CallID: "call", TaskEpoch: 1, Generation: 2, Operation: kind},
		Phase: "completed", Publication: "durable"}
}

const head = `{"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"2"},` +
	`"callId":"call","workspaceId":"work","relativePath":"note.md","operationId":"operation","computerGeneration":"3",` +
	`"origin":{"binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"4"},` +
	`"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"2"},"callId":"call",`

func TestEveryAnswerKeepsItsSpelling(t *testing.T) {
	write := stored("write")
	write.Receipt = &mutationct.Receipt{Operation: "write", RelativePath: "note.md", Bytes: 0, AfterSHA256: after}
	edit := stored("edit")
	edit.Receipt = &mutationct.Receipt{Operation: "edit", RelativePath: "note.md", Bytes: 5, Replacements: 1, BeforeSHA256: &before, AfterSHA256: after}
	remove := stored("remove")
	remove.Receipt = &mutationct.Receipt{Operation: "remove", RelativePath: "note.md", BeforeSHA256: &before}
	failed := stored("write")
	failed.Phase, failed.Failure = "failed", &mutationct.OutcomeFailure{Code: "WORKSPACE_CONFLICT", Source: "workspace", Retry: "never"}
	unknown := stored("write")
	unknown.Phase, unknown.Publication = "outcome_unknown", "memory_only"
	unknown.Failure = &mutationct.OutcomeFailure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
	for name, tc := range map[string]struct {
		input mutationct.Operation
		out   *mutationct.ConnectorResponse
		tail  string
	}{
		"write": {mutationct.Write{RelativePath: "note.md"}, write,
			`"operation":"write"},"phase":"completed","publication":"durable","receipt":{"operation":"write","relativePath":"note.md","bytes":"0","replacements":0,"afterSHA256":"` + after + `"}}`},
		"edit": {mutationct.Edit{RelativePath: "note.md", ExpectedSHA256: before}, edit,
			`"operation":"edit"},"phase":"completed","publication":"durable","receipt":{"operation":"edit","relativePath":"note.md","bytes":"5","replacements":1,"beforeSHA256":"` + before + `","afterSHA256":"` + after + `"}}`},
		"remove": {mutationct.Remove{RelativePath: "note.md", ExpectedSHA256: before}, remove,
			`"operation":"remove"},"phase":"completed","publication":"durable","removeReceipt":{"operation":"remove","relativePath":"note.md","beforeSHA256":"` + before + `"}}`},
		"failed": {nil, failed,
			`"operation":"write"},"phase":"failed","publication":"durable","failure":{"code":"WORKSPACE_CONFLICT","source":"workspace","retry":"never"}}`},
		"unknown": {nil, unknown,
			`"operation":"write"},"phase":"outcome_unknown","publication":"memory_only","failure":{"code":"WORKSPACE_MUTATION_OUTCOME_UNKNOWN","source":"operation-store","retry":"never"}}`},
	} {
		out, err := MutationResult(slotStub{}, "call", "operation", "work", "note.md", tc.input, tc.out)
		if err != nil {
			t.Fatal(name, err)
		}
		if got := spelled(t, out); got != head+tc.tail {
			t.Fatal(name, got)
		}
	}
}

func TestACrossedResultIsNoAnswer(t *testing.T) {
	if _, err := MutationResult(slotStub{}, "call", "op", "work", "note.md", nil, nil); err == nil {
		t.Fatal("empty result accepted")
	}
	out := stored("write")
	out.Receipt = &mutationct.Receipt{Operation: "write", RelativePath: "note.md", AfterSHA256: after}
	for name, input := range map[string]mutationct.Operation{
		"kind":   mutationct.Remove{RelativePath: "note.md", ExpectedSHA256: before},
		"before": mutationct.Write{RelativePath: "note.md", ExpectedSHA256: &before},
	} {
		if got, err := MutationResult(slotStub{}, "call", "operation", "work", "note.md", input, out); got != nil || err != errResultCrossed {
			t.Fatal(name, got, err)
		}
	}
	// An answer the wire cannot carry is refused as a crossed one.
	out.Origin.BuildID = strings.Repeat("x", 64*1024)
	if got, err := MutationResult(slotStub{}, "call", "operation", "work", "note.md", nil, out); got != nil || err != errResultCrossed {
		t.Fatal("an oversized answer", err)
	}
}
