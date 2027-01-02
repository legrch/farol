package workspace

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// asRead is a read of the wire as the operations log asks about it.
func asRead(body wire.ComputerReadRequest) *computerv1.ReadRequest {
	mustUint := func(value string) uint64 {
		number, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			panic(err)
		}
		return number
	}
	return &computerv1.ReadRequest{
		OwnerId:       body.OwnerId,
		SessionId:     body.SessionId,
		TaskId:        body.TaskId,
		TaskEpoch:     mustUint(body.TaskEpoch),
		ParticipantId: body.ParticipantId,
		TurnId:        body.TurnId,
		Generation:    mustUint(body.Generation),
		CallId:        body.CallId,
		WorkspaceId:   body.WorkspaceId,
		RelativePath:  body.RelativePath,
	}
}

func TestAuthorizeUsesTheCurrentGrantWithoutANativeRead(t *testing.T) {
	contract, native, access, body := readContractFixture(t)
	in := asRead(body)
	if binding := Serve(contract).Authorize(context.Background(), in); len(binding) != 64 {
		t.Fatal("no authority", binding)
	}
	foreign, _, _, _ := readContractFixture(t, func(b *authority.Binding) { b.OwnerID = "other" })
	if binding := Serve(foreign).Authorize(context.Background(), in); binding != "" {
		t.Fatal("a foreign owner was granted", binding)
	}
	access.RevokeParticipant("participant")
	if binding := Serve(contract).Authorize(context.Background(), in); binding != "" || native.calls != 0 {
		t.Fatal("a revoked authority was granted", binding, native.calls)
	}
}

func TestWhateverRefusesIsNoAuthority(t *testing.T) {
	_, _, _, body := readContractFixture(t)
	for name, err := range map[string]error{
		"no owner":  nil,
		"no answer": errors.New("no answer"),
		"refused":   refuses("AUTHORITY_EXPIRED", "task-grant")(),
	} {
		asked := 0
		resolve := func(context.Context, authority.Binding) (workspaces, error) {
			asked++
			return nil, err
		}
		if binding := Serve(dispatch(resolve)).Authorize(context.Background(), asRead(body)); binding != "" || asked != 1 {
			t.Error(name, binding, asked)
		}
	}
}

// Only a read that the wire would admit, of a whole file, reaches the owner.
func TestAuthorizeAsksNobodyAboutAnotherRead(t *testing.T) {
	contract, _, _, body := readContractFixture(t)
	asked := 0
	resolve := func(context.Context, authority.Binding) (workspaces, error) {
		asked++
		return contract, nil
	}
	for name, change := range map[string]func(*computerv1.ReadRequest){
		"owner":           func(in *computerv1.ReadRequest) { in.OwnerId = "" },
		"session":         func(in *computerv1.ReadRequest) { in.SessionId = "a b" },
		"task":            func(in *computerv1.ReadRequest) { in.TaskId = "" },
		"participant":     func(in *computerv1.ReadRequest) { in.ParticipantId = "" },
		"turn":            func(in *computerv1.ReadRequest) { in.TurnId = "" },
		"call":            func(in *computerv1.ReadRequest) { in.CallId = strings.Repeat("c", 129) },
		"workspace":       func(in *computerv1.ReadRequest) { in.WorkspaceId = "../w" },
		"no path":         func(in *computerv1.ReadRequest) { in.RelativePath = "" },
		"long path":       func(in *computerv1.ReadRequest) { in.RelativePath = strings.Repeat("p", 4097) },
		"unwritable path": func(in *computerv1.ReadRequest) { in.RelativePath = "\xff" },
		"a part":          func(in *computerv1.ReadRequest) { in.Range = &computerv1.ReadRange{Length: 4} },
	} {
		in := asRead(body)
		change(in)
		if binding := Serve(dispatch(resolve)).Authorize(context.Background(), in); binding != "" || asked != 0 {
			t.Error(name, binding, asked)
		}
	}
	in := asRead(body)
	in.RelativePath = strings.Repeat("p/", 2047) + "pp"
	if Serve(dispatch(resolve)).Authorize(context.Background(), in); asked != 1 {
		t.Error("the longest path was not asked about")
	}
}
