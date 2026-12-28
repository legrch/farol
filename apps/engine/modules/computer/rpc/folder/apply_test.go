package folder

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/pkg/envelope"
)

func TestApplyMakesTheEditUnderItsDeadline(t *testing.T) {
	mutation := &service.Mutation{OperationID: "operation", WorkspaceID: "workspace", ResultRetention: "durable", Redelivered: true,
		FolderWritten: capability.FolderWritten{RelativePath: "a.txt", Operation: "edit", Bytes: 7, Replacements: 1, AfterSHA256: strings.Repeat("a", 64)}}
	owner := &recorder{outcome: service.Outcome{Status: service.Done}, mutation: mutation, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.apply", "one", bodies()["computer.folder.apply"]), `{"status":"done",`+shownState+
		`,"mutation":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","operation":"edit","bytes":"7","replacements":1,`+
		`"afterSHA256":"`+mutation.AfterSHA256+`","resultRetention":"durable","redelivered":true}}`)
	owner.mutation = nil
	answers(t, call(t, methods, "computer.folder.apply", "two", bodies()["computer.folder.apply"]), `{"status":"done",`+shownState+`}`)
	want := service.ApplyCommand{Facts: told, OperationID: "operation", OldText: "a", NewText: "b"}
	if !owner.bounded || !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}

// slow is an owner whose edit lasts until it is told to end.
type slow struct {
	recorder
	begun, end chan struct{}
}

func (a *slow) Apply(ctx context.Context, c service.ApplyCommand) (*service.ApplyResult, error) {
	close(a.begun)
	<-a.end
	return a.recorder.Apply(ctx, c)
}

// The host keeps one entry for one operation, so a repeated request may neither
// enter nor leave while the edit runs.
func TestARepeatedEditLeavesTheEntryOfTheFirst(t *testing.T) {
	owner := &slow{recorder: recorder{outcome: service.Outcome{Status: service.Done}}, begun: make(chan struct{}), end: make(chan struct{})}
	var entries sync.Map
	methods := servedOver(t, owner, &owner.recorder, func(operation string) (func(), bool) {
		entries.Store(operation, true)
		return func() { entries.Delete(operation) }, true
	})
	body := bodies()["computer.folder.apply"]
	first := make(chan *envelope.Outcome, 1)
	go func() {
		out, _ := methods["computer.folder.apply"].Handle(context.Background(), envelope.Request{OperationID: "one", Body: []byte(body)})
		first <- out
	}()
	<-owner.begun
	answers(t, call(t, methods, "computer.folder.apply", "two", body), `{"status":"refused","code":"`+rules.CodeInProgress+`",`+shownState+`}`)
	if _, entered := entries.Load("operation"); !entered {
		t.Fatal("the edit under way lost its entry")
	}
	close(owner.end)
	answers(t, <-first, `{"status":"done",`+shownState+`}`)
	if _, entered := entries.Load("operation"); entered {
		t.Fatal("the edit stayed entered")
	}
}
