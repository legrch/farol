package mutation

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// The approval is renewed before the authority of the publication is read.
func TestSelfTestRenewsBeforeAuthority(t *testing.T) {
	cause := errors.New("cause")
	for _, failing := range []string{"renew", "authority", ""} {
		var calls []string
		step := func(name string) error {
			calls = append(calls, name)
			if name == failing {
				return cause
			}
			return nil
		}
		o := SelfTest{Renew: func(context.Context) error { return step("renew") },
			Authority: func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error) {
				return nil, step("authority")
			}}
		engines, err := o.Authorize(context.Background(), "op", connector.Publication{})
		want := []string{"renew", "authority"}
		if failing == "renew" {
			want = want[:1]
		}
		if !slices.Equal(calls, want) || (failing == "") != (err == nil) || (engines == nil) != (failing != "") {
			t.Fatal(failing, calls, err)
		}
	}
}

func TestSelfTestSelectionNamesTheRootIdentity(t *testing.T) {
	o := SelfTest{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	want := OwnerSelection{OperationID: "op", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer", ComputerGeneration: 3}
	if got := o.selection("op", 3); got != want {
		t.Fatalf("%+v", got)
	}
	if out, err := (SelfTest{}).Observe(context.Background(), "op", 3, "work", "path"); out != nil || err == nil {
		t.Fatal("observed without a journal", out, err)
	}
}

func TestSelfTestScratchKeepsTheEngineResult(t *testing.T) {
	cause := errors.New("cause")
	if out, err := scratchAnswer(nil, cause); out != nil || err != cause {
		t.Fatal(out, err)
	}
	out, err := scratchAnswer(&OwnerResult{Phase: "completed", Publication: "durable"}, cause)
	if err != cause || *out != (selftest.Scratch{Phase: "completed", Publication: "durable"}) {
		t.Fatal(out, err)
	}
	directory := state.DirectoryIdentity{Device: "1", Inode: "2"}
	out, err = scratchAnswer(&OwnerResult{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "failed", Publication: "durable",
		Scratch: state.ScratchBinding{RunID: "run"}, Receipt: &Receipt{Directory: directory}, Failure: &Failure{Code: "CODE"}}, nil)
	if err != nil || *out != (selftest.Scratch{OperationID: "op", WorkspaceID: "work", ComputerGeneration: 3, Phase: "failed", Publication: "durable",
		Receipt: true, Directory: directory, Scratch: state.ScratchBinding{RunID: "run"}, FailureCode: "CODE"}) {
		t.Fatal(out, err)
	}
}

func TestSelfTestRemovalKeepsTheEngineResult(t *testing.T) {
	cause := errors.New("cause")
	if out, err := removalAnswer(nil, cause); out != nil || err != cause {
		t.Fatal(out, err)
	}
	out, err := removalAnswer(&ScratchCleanupResult{Phase: "outcome_unknown", Publication: "memory_only", Failure: &Failure{Code: "CODE"}}, cause)
	if err != cause || *out != (selftest.Removal{Phase: "outcome_unknown", Publication: "memory_only", FailureCode: "CODE"}) {
		t.Fatal(out, err)
	}
}

func TestSelfTestFileMapsAWriteAndAnEditExactly(t *testing.T) {
	write := fileOperation(client.SelfTestFileInput{WorkspaceID: "work", RelativePath: "a/check.txt", Content: "before", ExpectedSHA256: "ignored", OldText: "x", NewText: "y"})
	if !reflect.DeepEqual(write, Write{RelativePath: "a/check.txt", Content: "before"}) {
		t.Fatal("write", write)
	}
	edit := fileOperation(client.SelfTestFileInput{WorkspaceID: "work", RelativePath: "a/check.txt", Edit: true, Content: "ignored", ExpectedSHA256: "hash", OldText: "before", NewText: "after"})
	if !reflect.DeepEqual(edit, Edit{RelativePath: "a/check.txt", ExpectedSHA256: "hash", Edits: []TextEdit{{OldText: "before", NewText: "after"}}}) {
		t.Fatal("edit", edit)
	}
}

func TestSelfTestOutcomeKeepsEveryConnectorFact(t *testing.T) {
	if out, err := fileAnswer((*MutateResult)(nil), nil); out != nil || err != nil {
		t.Fatal("no response became an outcome", out, err)
	}
	// A result without its response is an unknown outcome, never an absent one.
	var marked *Boundary
	if out, err := fileAnswer(&MutateResult{}, nil); out != nil || !errors.As(err, &marked) || marked.Err != nil {
		t.Fatal("empty response", out, err)
	}
	cause := &Unsettled{Cause: errors.New("lost")}
	if out, err := fileAnswer(&ObserveResult{Response: &ConnectorResult{}}, cause); out != nil || err != error(cause) {
		t.Fatal("error", out, err)
	}
	out, err := fileAnswer(&MutateResult{Response: &ConnectorResult{OperationID: "op", RelativePath: "a/check.txt", Phase: "completed", Publication: "durable",
		Receipt: &Receipt{Operation: "edit", AfterSHA256: "after"}, Failure: &Failure{Code: "CODE"}}}, nil)
	want := selftest.Outcome{OperationID: "op", Phase: "completed", Publication: "durable", RelativePath: "a/check.txt", Receipt: true, ReceiptKind: "edit", AfterSHA256: "after", FailureCode: "CODE"}
	if err != nil || *out != want {
		t.Fatal(out, err)
	}
	if bare, _ := fileAnswer(&ObserveResult{Response: &ConnectorResult{Phase: "failed"}}, nil); bare.Receipt || bare.ReceiptKind != "" || bare.FailureCode != "" {
		t.Fatal(bare)
	}
}

// The connector is read at each call, and one without a root refuses every one.
func TestSelfTestSlotReadsTheConnectorAtEachCall(t *testing.T) {
	read := 0
	s := SelfTestSlot{Connector: func() *Connector { read++; return nil }}
	if out, err := s.Disclosure(context.Background()); out != nil || err == nil || read != 1 {
		t.Fatal("disclosure", out, err, read)
	}
	if out, err := s.Observe(context.Background(), "op", "work", "path"); out != nil || err == nil || read != 2 {
		t.Fatal("observe", out, err, read)
	}
	if out, err := s.Mutate(context.Background(), "op", "call", client.SelfTestFileInput{}, capability.SelfTestRun{}); out != nil || err == nil || read != 3 {
		t.Fatal("mutate", out, err, read)
	}
}
