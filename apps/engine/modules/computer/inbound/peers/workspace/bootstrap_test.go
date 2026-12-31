package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func TestBootstrapMapsEveryInstructionVariantAndCompleteness(t *testing.T) {
	c, n, r := contextContractFixture(t)
	request := BootstrapRequest{OwnerID: r.OwnerID, SessionID: r.SessionID, TaskID: r.TaskID, TaskEpoch: r.TaskEpoch, ParticipantID: r.ParticipantID, TurnID: r.TurnID, Generation: r.Generation, CallID: r.CallID, WorkspaceID: r.WorkspaceID, RelativeDirectory: "."}
	for _, test := range []struct {
		native   error
		want     Instruction
		complete bool
	}{
		{nil, ReadInstruction{RelativePath: "AGENTS.md", Text: "rules", Bytes: 5}, true},
		{authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace"), MissingInstruction{RelativePath: "AGENTS.md"}, true},
		{authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace"), UnavailableInstruction{RelativePath: "AGENTS.md", Code: "WORKSPACE_NOT_TEXT"}, false},
	} {
		n.readErr = test.native
		out, err := c.Bootstrap(context.Background(), request)
		if err != nil || len(out.Instructions) != 1 || out.Instructions[0] != test.want || out.Complete != test.complete || out.Root != "/work" || out.ApprovedRoot != (Root{Path: "/work", Device: "1", Inode: "2"}) || out.CallID != r.CallID || out.Scope != "subtree" || out.Coverage == "" || out.Consistency == "" || out.Precedence == "" {
			t.Fatalf("%v: %+v %v", test.native, out, err)
		}
	}
	request.RelativeDirectory = "../outside"
	var failure *workspace.Failure
	if out, err := c.Bootstrap(context.Background(), request); out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_PATH_INVALID" {
		t.Fatal(out, err)
	}
}
