package probe

import (
	"encoding/json"
	"reflect"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// same compares two bodies as values and holds the first to the wire's shape.
func same(t *testing.T, got []byte, want string) {
	t.Helper()
	if err := wire.Validate("TaskCodexProbeResponse", got); err != nil {
		t.Fatal(err, string(got))
	}
	var one, other any
	if json.Unmarshal(got, &one) != nil || json.Unmarshal([]byte(want), &other) != nil || !reflect.DeepEqual(one, other) {
		t.Errorf("%s\nwant %s", got, want)
	}
}

func found() codex.Probed {
	return codex.Probed{Path: "/codex", SHA256: "a", Version: "1.2.3", Protocol: codex.Protocol, SchemaSHA256: "b",
		Handoff: codex.Witness{BaseSchemaSHA256: "b", SchemaSHA256: "c"}, Followup: codex.Witness{BaseSchemaSHA256: "c", SchemaSHA256: "d"},
		Message: codex.Witness{BaseSchemaSHA256: "c", SchemaSHA256: "e"}, Interrupt: codex.Witness{BaseSchemaSHA256: "c", SchemaSHA256: "f"}}
}

func spelled(t *testing.T, probed codex.Probed, want string) {
	t.Helper()
	answer, err := checked(probed)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	same(t, raw, want)
}

const (
	head = `{"status":"completed","host":{"executablePath":"/codex","executableSha256":"a","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"b",
"capabilities":{"dynamicTools":true,"correlatedToolCalls":true,"descendantObservation":true,"collabObservation":true,"compaction":true},`
	bound = `"executablePath":"/codex","executableSha256":"a","baseSchemaSha256":"b"`
)

func TestCheckedSpellsEveryProof(t *testing.T) {
	spelled(t, found(), head+`"taskSource":{"handoff":{`+bound+`,"status":"supported","contract":{"version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"c","projectBoundCreateStatus":true}},
"followup":{`+bound+`,"status":"supported","contract":{"kind":"codex-followup-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"c","schemaSha256":"d"}}},
"taskControls":{"message":{"kind":"codex-message-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"c","schemaSha256":"e"},
"interrupt":{"kind":"codex-interrupt-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"c","schemaSha256":"f"}},
"taskControlsRefused":{}}}`)
}

func TestCheckedSpellsWhyAProofIsMissing(t *testing.T) {
	probed := found()
	probed.Followup = codex.Witness{Code: codex.FollowupLacking}
	probed.Message, probed.Interrupt = codex.Witness{Code: codex.MessageLacking}, codex.Witness{Code: codex.SchemaUnsafe}
	spelled(t, probed, head+`"taskSource":{"handoff":{`+bound+`,"status":"supported","contract":{"version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"c","projectBoundCreateStatus":true}},
"followup":{`+bound+`,"status":"unavailable","code":"CODEX_HOST_FOLLOWUP_UNAVAILABLE"}},"taskControls":{"messageLacking":true},
"taskControlsRefused":{"message":"CODEX_HOST_MESSAGE_UNAVAILABLE","interrupt":"CODEX_HOST_SCHEMA_UNSAFE"}}}`)
	moved := codex.Witness{Code: codex.TaskSourceChanged}
	probed.Handoff, probed.Followup, probed.Message, probed.Interrupt = moved, moved, codex.Witness{}, codex.Witness{}
	gone := `{` + bound + `,"status":"unavailable","code":"CODEX_HOST_TASK_SOURCE_CHANGED"}`
	spelled(t, probed, head+`"taskSource":{"handoff":`+gone+`,"followup":`+gone+`},"taskControls":{},"taskControlsRefused":{}}}`)
}

func TestCheckedCarriesNoPathThatIsNotText(t *testing.T) {
	probed := found()
	probed.Path = "/\xff"
	if answer, err := checked(probed); answer != nil || err != errText {
		t.Fatal(answer, err)
	}
}
