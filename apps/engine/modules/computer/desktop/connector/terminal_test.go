package connector

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAnObservedEndKeepsItsFactsAndReadableExcerpts(t *testing.T) {
	code := uint32(2)
	text := "out"
	excerpt := wire.ComputerProcessAuditExcerpt{State: "filtered", Text: &text}
	end := &wire.ComputerProcessTerminalAudit{OperationId: "op", BuildId: "b", RuntimeId: "r", ExitCode: &code, ExitSignal: 9, RootWaited: true,
		OutputDrained: true, GroupCleanup: "confirmed", DescendantCleanup: "unknown", TimedOut: true, AuthorityLost: true,
		AuditDetails: &wire.ComputerProcessAuditDetails{Command: excerpt, Stdout: excerpt, Stderr: excerpt}}
	source := Ends(func(_ context.Context, operation, build, runtime string) *wire.ComputerProcessTerminalAudit {
		if operation != "op" || build != "b" || runtime != "r" {
			return nil
		}
		return end
	})
	reference := audit.Reference{OperationID: "op", BuildID: "b", RuntimeID: "r"}
	fact, ok := source.ProcessEnd(context.Background(), reference)
	want := audit.Facts{RootWaited: true, OutputDrained: true, GroupCleanup: "confirmed", DescendantCleanup: "unknown", TimedOut: true, AuthorityLost: true}
	if !ok || fact.Facts != want || *fact.ExitCode != 2 || fact.ExitSignal != 9 || fact.Damaged || fact.Details == nil || *fact.Details.Stdout.Text != "out" {
		t.Fatalf("%v %+v", ok, fact)
	}
	end.AuditDetails.Stdout.State = "not-a-state"
	if fact, _ = source.ProcessEnd(context.Background(), reference); !fact.Damaged || fact.Details != nil {
		t.Fatalf("%+v", fact)
	}
	end.AuditDetails = nil
	if fact, _ = source.ProcessEnd(context.Background(), reference); fact.Damaged || fact.Details != nil {
		t.Fatalf("%+v", fact)
	}
	if _, ok := source.ProcessEnd(context.Background(), audit.Reference{OperationID: "other"}); ok {
		t.Fatal("an end nobody observed")
	}
}
