package relay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func content(text string) capability.RelayContent {
	return capability.RelayContent{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", Generation: 2, CallID: "call", WorkspaceID: "work", RelativePath: "note.md", Text: text, Bytes: uint64(len(text)), SHA256: strings.Repeat("c", 64)}
}

// sealing is an owner whose read seals text and remembers the receipt it kept.
func sealing(text string, kept *capability.RelayReceipt) *owner {
	return &owner{read: func(c relaysvc.ReadCommand) error {
		if c.OperationID != "operation" || c.Handle != "handle" || c.CallID != "call" || c.WorkspaceID != "work" || c.RelativePath != "note.md" {
			return errors.New("command")
		}
		sealed, err := c.Seal(content(text), "receipt")
		*kept = sealed
		return err
	}}
}

func TestReadBindsTheReceiptToTheExactOutput(t *testing.T) {
	var kept capability.RelayReceipt
	a := New(sealing("test", &kept), host)
	out, err := a.Read(context.Background(), "operation", input())
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(out.Output))
	want := wire.ChatComputerReceipt{ReceiptId: "receipt", HandleId: "handle", CallId: "call", RelayBinding: input().RelayBinding, RequestSHA256: input().RequestSHA256, OutputSHA256: hex.EncodeToString(digest[:]), OutputBytes: fmt.Sprint(len(out.Output))}
	if out.Receipt != want || kept != receipt(want) {
		t.Fatal(out.Receipt, kept)
	}
	const raw = `{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"2","callId":"call","workspaceId":"work","relativePath":"note.md","text":"test","bytes":"4","sha256":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}`
	if out.Output != raw {
		t.Fatal(out.Output)
	}
	result, err := a.Methods()["chat.computer.read"].Handle(context.Background(), request("operation", input()))
	var framed wire.ChatComputerOutput
	if err != nil || result.Status != "ok" || json.Unmarshal(result.Data, &framed) != nil || framed != *out {
		t.Fatal(result, err)
	}
}

func TestReadBoundsTheOutputAndTheFrame(t *testing.T) {
	for _, c := range []struct {
		quotes int
		code   string
	}{{262144, "chat_computer_output_invalid"}, {261960, "chat_computer_frame_bound"}} {
		var kept capability.RelayReceipt
		a := New(sealing(strings.Repeat(`"`, c.quotes), &kept), host)
		out, err := a.Methods()["chat.computer.read"].Handle(context.Background(), request("operation", input()))
		if out != nil || err == nil || err.Error() != c.code {
			t.Fatal(c.quotes, err)
		}
		// Only the frame bound follows a kept receipt, which no host then holds.
		if (kept == capability.RelayReceipt{}) != (c.code == "chat_computer_output_invalid") {
			t.Fatal("receipt", c.code)
		}
	}
}

func TestReadRefusesBeforeItsOwner(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	bad := input()
	bad.RequestSHA256 = "bad"
	o := &owner{}
	for _, c := range []struct {
		a         *Adapter
		ctx       context.Context
		operation string
		in        wire.ChatComputerRead
	}{{nil, context.Background(), "operation", input()}, {New(nil, host), context.Background(), "operation", input()}, {New(o, host), nil, "operation", input()},
		{New(o, host), cancelled, "operation", input()}, {New(o, host), context.Background(), "", input()}, {New(o, host), context.Background(), "operation", bad}} {
		if out, err := c.a.Read(c.ctx, c.operation, c.in); out != nil || err == nil || !strings.HasPrefix(err.Error(), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE") {
			t.Fatal(out, err)
		}
	}
	if o.calls != 0 {
		t.Fatal("reached the owner")
	}
}

func TestReadReturnsNothingWithAFailedRead(t *testing.T) {
	failure := errors.New("failure")
	o := &owner{read: func(c relaysvc.ReadCommand) error {
		if _, err := c.Seal(content("test"), "receipt"); err != nil {
			return err
		}
		return failure
	}}
	if out, err := New(o, host).Read(context.Background(), "operation", input()); out != nil || err != failure {
		t.Fatal(out, err)
	}
}
