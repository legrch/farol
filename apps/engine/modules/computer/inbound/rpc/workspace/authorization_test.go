package workspace

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// asRead is a read of the wire in the values of the contract.
func asRead(body wire.ComputerReadRequest) workspacect.ReadRequest {
	mustUint := func(value string) uint64 {
		number, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			panic(err)
		}
		return number
	}
	return workspacect.ReadRequest{OwnerID: body.OwnerId, SessionID: body.SessionId, TaskID: body.TaskId, TaskEpoch: mustUint(body.TaskEpoch),
		ParticipantID: body.ParticipantId, TurnID: body.TurnId, Generation: mustUint(body.Generation), CallID: body.CallId, WorkspaceID: body.WorkspaceId, RelativePath: body.RelativePath}
}

func TestAuthorizeUsesTheCurrentGrantWithoutANativeRead(t *testing.T) {
	contract, native, access, body := readContractFixture(t)
	in := asRead(body)
	if binding := authorizeRead(context.Background(), only(contract), in); len(binding) != 64 {
		t.Fatal("no authority", binding)
	}
	foreign, _, _, _ := readContractFixture(t, func(b *authority.Binding) { b.OwnerID = "other" })
	if binding := authorizeRead(context.Background(), only(foreign), in); binding != "" {
		t.Fatal("a foreign owner was granted", binding)
	}
	access.RevokeParticipant("participant")
	if binding := authorizeRead(context.Background(), only(contract), in); binding != "" || native.calls != 0 {
		t.Fatal("a revoked authority was granted", binding, native.calls)
	}
}

func TestWhateverRefusesIsNoAuthority(t *testing.T) {
	_, _, _, body := readContractFixture(t)
	for name, err := range map[string]error{
		"no owner": nil, "no answer": errors.New("no answer"), "refused": refuses("AUTHORITY_EXPIRED", "task-grant")(),
	} {
		asked := 0
		resolve := func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) {
			asked++
			return nil, err
		}
		if binding := authorizeRead(context.Background(), resolve, asRead(body)); binding != "" || asked != 1 {
			t.Error(name, binding, asked)
		}
	}
}

// Only a read that the wire would admit, of a whole file, reaches the owner.
func TestAuthorizeAsksNobodyAboutAnotherRead(t *testing.T) {
	contract, _, _, body := readContractFixture(t)
	asked := 0
	resolve := func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) {
		asked++
		return contract, nil
	}
	for name, change := range map[string]func(*workspacect.ReadRequest){
		"owner":           func(in *workspacect.ReadRequest) { in.OwnerID = "" },
		"session":         func(in *workspacect.ReadRequest) { in.SessionID = "a b" },
		"task":            func(in *workspacect.ReadRequest) { in.TaskID = "" },
		"participant":     func(in *workspacect.ReadRequest) { in.ParticipantID = "" },
		"turn":            func(in *workspacect.ReadRequest) { in.TurnID = "" },
		"call":            func(in *workspacect.ReadRequest) { in.CallID = strings.Repeat("c", 129) },
		"workspace":       func(in *workspacect.ReadRequest) { in.WorkspaceID = "../w" },
		"no path":         func(in *workspacect.ReadRequest) { in.RelativePath = "" },
		"long path":       func(in *workspacect.ReadRequest) { in.RelativePath = strings.Repeat("p", 4097) },
		"unwritable path": func(in *workspacect.ReadRequest) { in.RelativePath = "\xff" },
		"a part":          func(in *workspacect.ReadRequest) { in.Range = &workspacect.Range{Length: 4} },
	} {
		in := asRead(body)
		change(&in)
		if binding := authorizeRead(context.Background(), resolve, in); binding != "" || asked != 0 {
			t.Error(name, binding, asked)
		}
	}
	in := asRead(body)
	in.RelativePath = strings.Repeat("p/", 2047) + "pp"
	if authorizeRead(context.Background(), resolve, in); asked != 1 {
		t.Error("the longest path was not asked about")
	}
}
