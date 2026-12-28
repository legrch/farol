package selftest

import (
	"encoding/json"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// written is message as it is answered, without the spaces protojson varies.
func written(t *testing.T, message proto.Message) string {
	t.Helper()
	raw, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	compact, err := json.Marshal(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return string(compact)
}

// The request's publication reaches the selection field by field.
func TestPublicationKeepsEveryField(t *testing.T) {
	got := publication(&computerv1.AuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: "digest", PublishOperationId: "publication"})
	if got.Fence != "1" || got.StoreRevision != "4" || got.SettingsRevision != "8" || got.Generation != "3" || got.ApprovalDigest != "digest" || got.PublishOperationID != "publication" {
		t.Fatal(got)
	}
}

// Every member of a report is spelled as the wire has it, and an empty
// optional one is left out.
func TestReportSpellsEveryMember(t *testing.T) {
	out, err := report(listedBinding(testOperation, 4), service.Report{Status: "partial", Steps: []service.Step{
		{Name: "shell cancel", Status: "pass", Code: "code", Operation: "operation", Handle: "handle", CancelOperation: "cancel", DescendantCleanup: "pending"},
		{Name: "git and hooks", Status: "not_tested"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := written(t, out); got != `{"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"work","computerGeneration":"3","planVersion":"4","status":"partial","steps":[{"name":"shell cancel","status":"pass","code":"code","operationId":"operation","handle":"handle","cancelOperationId":"cancel","descendantCleanup":"pending"},{"name":"git and hooks","status":"not_tested"}]}` {
		t.Fatal(got)
	}
}

func TestTextOfTheStoreIsValidInAMessage(t *testing.T) {
	if text("a\xff") != "a\uFFFD" || optional("") != nil || *optional("a\xff") != "a\uFFFD" {
		t.Fatal(text("a\xff"))
	}
}
