package mutation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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

func stored(kind string) *mutation.ConnectorOutcome {
	return &mutation.ConnectorOutcome{Outcome: mutation.Outcome{
		OperationID:        "operation",
		WorkspaceID:        "work",
		ComputerGeneration: 3,
		Phase:              "completed",
		Publication:        "durable",
	},
		RelativePath: "note.md",
		Origin: mutation.ConnectorOrigin{
			Client:              identity.ChatGPT,
			BuildID:             "build",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: 4,
			SessionID:           "session",
			TaskID:              "task",
			ParticipantID:       "participant",
			TurnID:              "turn",
			CallID:              "call",
			TaskEpoch:           1,
			Generation:          2,
			Operation:           mutation.Kind(kind),
		}}
}

const head = `{"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"2"},` +
	`"callId":"call","workspaceId":"work","relativePath":"note.md","operationId":"operation","computerGeneration":"3",` +
	`"origin":{"binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"4"},` +
	`"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"2"},"callId":"call",`

func TestEveryAnswerKeepsItsSpelling(t *testing.T) {
	write := stored("write")
	write.Receipt = &mutation.Receipt{
		Operation:    "write",
		RelativePath: "note.md",
		Bytes:        0,
		AfterSHA256:  after,
	}
	edit := stored("edit")
	edit.Receipt = &mutation.Receipt{
		Operation:    "edit",
		RelativePath: "note.md",
		Bytes:        5,
		Replacements: 1,
		BeforeSHA256: &before,
		AfterSHA256:  after,
	}
	remove := stored("remove")
	remove.Receipt = &mutation.Receipt{
		Operation:    "remove",
		RelativePath: "note.md",
		BeforeSHA256: &before,
	}
	failed := stored("write")
	failed.Phase, failed.Failure = "failed", &mutation.Failure{
		Code:   "WORKSPACE_CONFLICT",
		Source: "workspace",
	}
	unknown := stored("write")
	unknown.Phase, unknown.Publication = "outcome_unknown", "memory_only"
	unknown.Failure = &mutation.Failure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
	}
	for name, tc := range map[string]struct {
		input mutation.Operation
		out   *mutation.ConnectorOutcome
		tail  string
	}{
		"write": {mutation.Write{RelativePath: "note.md"}, write,
			`"operation":"write"},"phase":"completed","publication":"durable","receipt":{"operation":"write","relativePath":"note.md","bytes":"0","replacements":0,"afterSHA256":"` + after + `"}}`},
		"edit": {mutation.Edit{
			RelativePath:   "note.md",
			ExpectedSHA256: before,
		}, edit,
			`"operation":"edit"},"phase":"completed","publication":"durable","receipt":{"operation":"edit","relativePath":"note.md","bytes":"5","replacements":1,"beforeSHA256":"` + before + `","afterSHA256":"` + after + `"}}`},
		"remove": {mutation.Remove{
			RelativePath:   "note.md",
			ExpectedSHA256: before,
		}, remove,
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
	out.Receipt = &mutation.Receipt{
		Operation:    "write",
		RelativePath: "note.md",
		AfterSHA256:  after,
	}
	for name, input := range map[string]mutation.Operation{
		"kind":   mutation.Remove{RelativePath: "note.md", ExpectedSHA256: before},
		"before": mutation.Write{RelativePath: "note.md", ExpectedSHA256: &before},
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

// A connector generation past the safe integers of the desktop is told whole.
func TestConnectorContractFullUint64ConnectorGenerationMapping(t *testing.T) {
	for generation, spelledAs := range map[uint64]string{
		9007199254740993: "9007199254740993",
		^uint64(0):       "18446744073709551615",
	} {
		source := stored("write")
		source.Receipt = &mutation.Receipt{
			Operation:    "write",
			RelativePath: "note.md",
			AfterSHA256:  after,
		}
		source.Origin.ConnectorGeneration = generation
		out, err := MutationResult(slotStub{}, "call", "operation", "work", "note.md", nil, source)
		if err != nil || out.GetOrigin().GetBinding().GetConnectorGeneration() != spelledAs {
			t.Fatalf("connector generation %d lost precision: %v %v", generation, out, err)
		}
		source.Origin.ConnectorGeneration = 1
		if out.GetOrigin().GetBinding().GetConnectorGeneration() != spelledAs {
			t.Fatal("connector generation aliases the engine's origin")
		}
	}
}
