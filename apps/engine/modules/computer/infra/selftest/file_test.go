package selftest

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
)

func TestFileRequestMapsAWriteAndAnEditExactly(t *testing.T) {
	write := FileRequest(client.SelfTestFileInput{WorkspaceID: "work", RelativePath: "a/check.txt", Content: "before", ExpectedSHA256: "ignored", OldText: "x", NewText: "y"})
	if !reflect.DeepEqual(write, mutationct.ConnectorRequest{WorkspaceID: "work", Operation: mutationct.Write{RelativePath: "a/check.txt", Content: "before"}}) {
		t.Fatal("write", write)
	}
	edit := FileRequest(client.SelfTestFileInput{WorkspaceID: "work", RelativePath: "a/check.txt", Edit: true, Content: "ignored", ExpectedSHA256: "hash", OldText: "before", NewText: "after"})
	want := mutationct.ConnectorRequest{WorkspaceID: "work", Operation: mutationct.Edit{RelativePath: "a/check.txt", ExpectedSHA256: "hash", Edits: []mutationct.TextEdit{{OldText: "before", NewText: "after"}}}}
	if !reflect.DeepEqual(edit, want) {
		t.Fatal("edit", edit)
	}
}

func TestOutcomeKeepsEveryConnectorFact(t *testing.T) {
	if Outcome(nil) != nil {
		t.Fatal("no response became an outcome")
	}
	out := Outcome(&mutationct.ConnectorResponse{OperationID: "op", RelativePath: "a/check.txt", Phase: "completed", Publication: "durable",
		Receipt: &mutationct.Receipt{Operation: "edit", AfterSHA256: "after"}, Failure: &mutationct.OutcomeFailure{Code: "CODE"}})
	want := client.SelfTestOutcome{OperationID: "op", Phase: "completed", Publication: "durable", RelativePath: "a/check.txt", Receipt: true, ReceiptKind: "edit", AfterSHA256: "after", FailureCode: "CODE"}
	if *out != want {
		t.Fatal(out)
	}
	if bare := Outcome(&mutationct.ConnectorResponse{Phase: "failed"}); bare.Receipt || bare.ReceiptKind != "" || bare.FailureCode != "" {
		t.Fatal(bare)
	}
}
