package relay

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
)

func relayed() capability.RelayInvocation {
	return capability.RelayInvocation{OperationID: "operation", Binding: peer.IntentBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", TurnGeneration: 2}, CallID: "call", WorkspaceID: "work"}
}

func TestMutationKeepsItsOwnCopyOfTheInput(t *testing.T) {
	hash := strings.Repeat("a", 64)
	edits := []mutationct.TextEdit{{OldText: "a", NewText: "b"}}
	write := NewMutation(mutationct.Write{RelativePath: "note.md", Content: "x", ExpectedSHA256: &hash})
	edit := NewMutation(mutationct.Edit{RelativePath: "note.md", ExpectedSHA256: hash, Edits: edits})
	hash, edits[0].NewText = "changed", "changed"
	if got := write.request(relayed()).Operation.(mutationct.Write); *got.ExpectedSHA256 != strings.Repeat("a", 64) {
		t.Fatal("aliased hash")
	}
	first := edit.request(relayed()).Operation.(mutationct.Edit)
	first.Edits[0].NewText = "changed"
	if got := edit.request(relayed()).Operation.(mutationct.Edit); got.Edits[0].NewText != "b" {
		t.Fatal("aliased edits")
	}
	r := write.request(relayed())
	if r.OperationID != "operation" || r.OwnerID != "owner" || r.SessionID != "session" || r.TaskID != "task" || r.TaskEpoch != 1 || r.ParticipantID != "participant" || r.TurnID != "turn" || r.Generation != 2 || r.CallID != "call" || r.WorkspaceID != "work" {
		t.Fatal(r)
	}
	if _, ok := NewMutation(mutationct.Remove{RelativePath: "note.md"}).input.(mutationct.Remove); !ok {
		t.Fatal("removal lost")
	}
}

func TestMutationCheckRefusesInvalidAndOversizedRequests(t *testing.T) {
	ctx := context.Background()
	if err := NewMutation(mutationct.Write{RelativePath: "note.md", Content: "x"}).Check(ctx, relayed()); err != nil {
		t.Fatal(err)
	}
	for _, input := range []mutationct.Operation{nil, mutationct.Write{RelativePath: "../escape"}, mutationct.Write{RelativePath: "note.md", Content: strings.Repeat("x", 512*1024)}} {
		err := NewMutation(input).Check(ctx, relayed())
		var failure *mutationct.Failure
		if !errors.As(err, &failure) || *failure != (mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}) {
			t.Fatal(err)
		}
	}
}

func TestOperationExecutesOnce(t *testing.T) {
	ctx := context.Background()
	o := &Operation{contract: mutationct.New(mutationsvc.New()), request: NewMutation(mutationct.Write{RelativePath: "note.md"}).request(relayed())}
	// A service without execution owners refuses, and the attempt is spent.
	if out, err := o.Execute(ctx); out != nil || err == nil || !o.attempted {
		t.Fatal(out, err)
	}
	out, err := o.Execute(ctx)
	var failure *mutationct.Failure
	if out != nil || !errors.As(err, &failure) || *failure != (mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}) {
		t.Fatal(out, err)
	}
	if out, err := o.Read(ctx); out != nil || err == nil {
		t.Fatal("read without execution owners", out)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	fresh := &Operation{contract: o.contract, request: o.request}
	for _, c := range []struct {
		o   *Operation
		ctx context.Context
	}{{nil, ctx}, {&Operation{}, ctx}, {fresh, nil}, {fresh, cancelled}} {
		for _, call := range []func(context.Context) (capability.RelayOutcome, error){c.o.Execute, c.o.Read} {
			if out, err := call(c.ctx); out != nil || err == nil || !strings.HasPrefix(err.Error(), "COMPUTER_INVALID_REQUEST") {
				t.Fatal(out, err)
			}
		}
	}
	if fresh.attempted {
		t.Fatal("refused context spent the attempt")
	}
}

func TestOutcomeReportsPublication(t *testing.T) {
	phase, publication := Outcome{Response: &mutationct.ExecuteResponse{Phase: "completed", Publication: "durable"}}.Published()
	if phase != "completed" || publication != "durable" {
		t.Fatal(phase, publication)
	}
	if phase, publication = (Outcome{}).Published(); phase != "" || publication != "" {
		t.Fatal("empty outcome published")
	}
}

func TestQualifiedRefusesPartialWriteOwners(t *testing.T) {
	complete := capability.RelayMutations{Repository: struct{ repo.MutationRepository }{}, Native: struct{ store.MutableWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
	if err := Qualified(complete); err != nil {
		t.Fatal(err)
	}
	repository, native, digester := complete, complete, complete
	repository.Repository, native.Native, digester.Digester = nil, nil, nil
	for name, owners := range map[string]capability.RelayMutations{"none": {}, "repository": repository, "native": native, "digester": digester} {
		if err := Qualified(owners); !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
	var failure *mutationct.Failure
	if !errors.As(Invalid(), &failure) || *failure != (mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}) {
		t.Fatal(Invalid())
	}
}
