package relay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// written is an attempt of input's write and the response that answers it.
func written(action mutationct.Operation) (*Operation, Outcome) {
	in := mutationct.ExecuteRequest{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", Generation: 2, CallID: "call", WorkspaceID: "work", Operation: action}
	content := ""
	if write, ok := action.(mutationct.Write); ok {
		content = write.Content
	}
	digest := sha256.Sum256([]byte(content))
	out := &mutationct.ExecuteResponse{OperationID: "operation", WorkspaceID: "work", CallID: "call", TurnID: "turn", Generation: 2, Phase: "completed", Publication: "durable",
		Receipt: &mutationct.Receipt{Operation: "write", RelativePath: "note.md", Bytes: uint64(len(content)), AfterSHA256: hex.EncodeToString(digest[:])}}
	return &Operation{request: in}, Outcome{Response: out}
}

func TestMutateEncodesWhatItVerifiedAndBindsItsReceipt(t *testing.T) {
	var kept capability.RelayReceipt
	var seen mutationct.Operation
	o := &owner{mutate: func(c relaysvc.MutateCommand) error {
		if c.OperationID != "operation" || c.Handle != "handle" || c.CallID != "call" || c.WorkspaceID != "work" {
			return errors.New("command")
		}
		seen = c.Mutation.(*Mutation).input
		attempted, answered := written(seen)
		if edit, ok := seen.(mutationct.Edit); ok {
			answered.Response.Receipt.Operation, answered.Response.Receipt.Replacements = "edit", 1
			answered.Response.Receipt.BeforeSHA256 = &edit.ExpectedSHA256
			answered.Response.Receipt.Bytes, answered.Response.Receipt.AfterSHA256 = 3, strings.Repeat("d", 64)
		}
		if err := c.Verify(attempted, answered); err != nil {
			return err
		}
		sealed, err := c.Seal("receipt")
		kept = sealed
		return err
	}}
	a := New(o, host)
	write := wire.ChatComputerWrite{HandleId: "handle", CallId: "call", RelayBinding: input().RelayBinding, RequestSHA256: input().RequestSHA256, WorkspaceId: "work", RelativePath: "note.md", Content: "test"}
	edit := wire.ChatComputerEdit{HandleId: "handle", CallId: "call", RelayBinding: input().RelayBinding, RequestSHA256: input().RequestSHA256, WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("e", 64), Edits: []wire.ComputerTextEdit{{OldText: "a", NewText: "b"}}}
	for _, c := range []struct {
		method string
		body   any
		want   mutationct.Operation
	}{{"chat.computer.write", write, mutationct.Write{RelativePath: "note.md", Content: "test"}},
		{"chat.computer.edit", edit, mutationct.Edit{RelativePath: "note.md", ExpectedSHA256: edit.ExpectedSHA256, Edits: []mutationct.TextEdit{{OldText: "a", NewText: "b"}}}}} {
		result, err := a.Methods()[c.method].Handle(context.Background(), request("operation", c.body))
		if err != nil || result.Status != "ok" || !reflect.DeepEqual(seen, c.want) {
			t.Fatal(c.method, result, err, seen)
		}
		digest := sha256.Sum256([]byte(decode(t, result.Data).Output))
		sealed := decode(t, result.Data)
		if kept != receipt(sealed.Receipt) || sealed.Receipt.ReceiptId != "receipt" || sealed.Receipt.OutputSHA256 != hex.EncodeToString(digest[:]) || sealed.Receipt.OutputBytes != fmt.Sprint(len(sealed.Output)) || wire.Validate("ComputerMutationResponse", []byte(sealed.Output)) != nil {
			t.Fatal(sealed, kept)
		}
	}
}

func TestMutateReturnsNothingWithoutASettledOwner(t *testing.T) {
	failure := errors.New("unsettled")
	o := &owner{mutate: func(c relaysvc.MutateCommand) error {
		attempted, answered := written(mutationct.Write{RelativePath: "note.md", Content: "test"})
		if err := c.Verify(attempted, answered); err != nil {
			return err
		}
		return failure
	}}
	if out, err := New(o, host).Mutate(context.Background(), "operation", input(), mutationct.Write{RelativePath: "note.md"}); out != nil || err != failure {
		t.Fatal(out, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	bad := input()
	bad.RequestSHA256 = "bad"
	calls := o.calls
	for _, c := range []struct {
		a         *Adapter
		ctx       context.Context
		operation string
		in        wire.ChatComputerRead
	}{{nil, context.Background(), "operation", input()}, {New(nil, host), context.Background(), "operation", input()}, {New(o, host), nil, "operation", input()},
		{New(o, host), cancelled, "operation", input()}, {New(o, host), context.Background(), "", input()}, {New(o, host), context.Background(), "operation", bad}} {
		if out, err := c.a.Mutate(c.ctx, c.operation, c.in, mutationct.Write{RelativePath: "note.md"}); out != nil || err == nil || !strings.HasPrefix(err.Error(), "COMPUTER_INVALID_REQUEST") {
			t.Fatal(out, err)
		}
	}
	if o.calls != calls {
		t.Fatal("reached the owner")
	}
}

func TestMutateAcceptsOnlyAWriteOrEditOfTheNamedPath(t *testing.T) {
	o := &owner{}
	for name, action := range map[string]mutationct.Operation{
		"none":          nil,
		"removal":       mutationct.Remove{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("e", 64)},
		"crossed write": mutationct.Write{RelativePath: "other.md"},
		"crossed edit":  mutationct.Edit{RelativePath: "other.md"},
	} {
		out, err := New(o, host).Mutate(context.Background(), "operation", input(), action)
		if out != nil || err == nil || !strings.HasPrefix(err.Error(), "COMPUTER_INVALID_REQUEST") || o.calls != 0 {
			t.Fatal(name, out, err, o.calls)
		}
	}
}

func decode(t *testing.T, raw []byte) wire.ChatComputerOutput {
	t.Helper()
	var out wire.ChatComputerOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// A receipt that contradicts its request leaves the file possibly changed: the
// call ends as an error, which the channel reports as unknown, and nothing is
// sealed.
func TestMutateSealsNothingForAReceiptOfOtherContent(t *testing.T) {
	sealed := false
	o := &owner{mutate: func(c relaysvc.MutateCommand) error {
		attempted, answered := written(c.Mutation.(*Mutation).input)
		answered.Response.Receipt.Bytes++
		if err := c.Verify(attempted, answered); err != nil {
			return err
		}
		sealed = true
		return nil
	}}
	write := wire.ChatComputerWrite{HandleId: "handle", CallId: "call", RelayBinding: input().RelayBinding, RequestSHA256: input().RequestSHA256, WorkspaceId: "work", RelativePath: "note.md", Content: "test"}
	out, err := New(o, host).Methods()["chat.computer.write"].Handle(context.Background(), request("operation", write))
	if out != nil || err != errResultCrossed || sealed || o.calls != 1 {
		t.Fatal(out, err, sealed, o.calls)
	}
}
