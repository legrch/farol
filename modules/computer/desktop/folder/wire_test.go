package folder

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/modules/computer/app/services/folder"
	"github.com/legrch/farol/modules/computer/domain/authority"
	rules "github.com/legrch/farol/modules/computer/domain/folder"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// recorder answers every command and remembers what it was asked.
type recorder struct {
	calls    []any
	bounded  bool
	outcome  service.Outcome
	mutation *service.Mutation
	preview  *service.Preview
	// taken: another holds the authority; full: no edit is admitted. held counts
	// what the command runs under.
	taken, full bool
	held, under int
	facts       service.Facts
}

func (a *recorder) reserve(context.Context) (func(), bool) { return a.hold(a.taken) }
func (a *recorder) enter(string) (func(), bool)            { return a.hold(a.full) }
func (a *recorder) hold(refused bool) (func(), bool) {
	if refused {
		return nil, false
	}
	a.held++
	return func() { a.held-- }, true
}

func (a *recorder) note(ctx context.Context, command any) {
	a.calls, a.under = append(a.calls, command), a.held
	_, a.bounded = ctx.Deadline()
}

func (a *recorder) Discard(ctx context.Context, c service.DiscardCommand) (*service.DiscardResult, error) {
	a.note(ctx, c)
	return &service.DiscardResult{Outcome: a.outcome}, nil
}
func (a *recorder) Pick(ctx context.Context, c service.PickCommand) (*service.PickResult, error) {
	a.note(ctx, c)
	return &service.PickResult{Outcome: a.outcome, SelectionID: "selection", DisplayPath: c.Picked.Root}, nil
}
func (a *recorder) Add(ctx context.Context, c service.AddCommand) (*service.AddResult, error) {
	a.note(ctx, c)
	return &service.AddResult{Outcome: a.outcome, WorkspaceID: "workspace"}, nil
}
func (a *recorder) Check(ctx context.Context, c service.CheckCommand) (*service.CheckResult, error) {
	a.note(ctx, c)
	return &service.CheckResult{Outcome: a.outcome}, nil
}
func (a *recorder) Verify(ctx context.Context, c service.VerifyCommand) (*service.VerifyResult, error) {
	a.note(ctx, c)
	return &service.VerifyResult{Outcome: a.outcome, WritableByOthers: true, Drift: rules.Renumbered}, nil
}
func (a *recorder) Withdraw(ctx context.Context, c service.WithdrawCommand) (*service.WithdrawResult, error) {
	a.note(ctx, c)
	return &service.WithdrawResult{Outcome: a.outcome, Settled: true, Drifts: []rules.Drift{rules.Different}, Vanished: 1, Withdrawn: true}, nil
}
func (a *recorder) List(ctx context.Context, q service.ListQuery) (*service.ListResult, error) {
	a.note(ctx, q)
	return &service.ListResult{Outcome: a.outcome, Entries: []string{"a/", "b"}, Truncated: true}, nil
}
func (a *recorder) Search(ctx context.Context, q service.SearchQuery) (*service.SearchResult, error) {
	a.note(ctx, q)
	return &service.SearchResult{Outcome: a.outcome, Matches: []capability.FolderMatch{{Path: "a", Line: 3, Text: "x", Truncated: true}}, ScanLimited: true}, nil
}
func (a *recorder) Prepare(ctx context.Context, c service.PrepareCommand) (*service.PrepareResult, error) {
	a.note(ctx, c)
	return &service.PrepareResult{Outcome: a.outcome, Preview: a.preview, Root: "/root"}, nil
}
func (a *recorder) Preview(ctx context.Context, c service.PreviewCommand) (*service.PreviewResult, error) {
	a.note(ctx, c)
	return &service.PreviewResult{Outcome: a.outcome, Preview: a.preview}, nil
}
func (a *recorder) Cancel(ctx context.Context, c service.CancelCommand) (*service.CancelResult, error) {
	a.note(ctx, c)
	return &service.CancelResult{Outcome: a.outcome}, nil
}
func (a *recorder) Apply(ctx context.Context, c service.ApplyCommand) (*service.ApplyResult, error) {
	a.note(ctx, c)
	return &service.ApplyResult{Outcome: a.outcome, Mutation: a.mutation}, nil
}
func (a *recorder) Observe(ctx context.Context, q service.ObserveQuery) (*service.ObserveResult, error) {
	a.note(ctx, q)
	return &service.ObserveResult{Outcome: a.outcome, Mutation: a.mutation}, nil
}
func (a *recorder) Acknowledge(ctx context.Context, c service.AcknowledgeCommand) (*service.AcknowledgeResult, error) {
	a.note(ctx, c)
	return &service.AcknowledgeResult{Outcome: a.outcome}, nil
}

func served(owner *recorder) map[string]desktop.Method {
	claimed := fence.New()
	return Wire{Folders: owner, Claim: claimed.Claim, Reserve: owner.reserve, Enter: owner.enter,
		Facts: func() service.Facts { return owner.facts }, Shown: func(context.Context) (wire.SettingsDocumentState, error) {
			return wire.SettingsDocumentState{Sequence: "4", Served: "none"}, nil
		}}.Methods()
}

func call(t *testing.T, methods map[string]desktop.Method, method, operation, body string) *desktop.Outcome {
	t.Helper()
	found, known := methods[method]
	if !known || !found.Concurrent {
		t.Fatal(method, "is not a concurrent method")
	}
	out, err := found.Handle(context.Background(), desktop.Request{OperationID: operation, Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func decoded[T any](t *testing.T, shape string, out *desktop.Outcome) T {
	t.Helper()
	if out.Status != "ok" || wire.Validate(shape, out.Data) != nil {
		t.Fatal(shape, out.Status, out.Code, string(out.Data))
	}
	var value T
	if err := json.Unmarshal(out.Data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

const (
	quiet = `{"agent":false,"connecting":false,"closed":false,"editing":false}`
	busy  = `{"agent":true,"connecting":true,"closed":true,"editing":true}`
)

// told is what this process holds, whatever a request says.
var told = service.Facts{Agent: true, Connecting: true}

// An effect consumes its operation ID before the command and a repeated one runs
// nothing; a query takes none.
func TestWireEffectsAreConsumedOnce(t *testing.T) {
	owner := &recorder{outcome: service.Outcome{Status: service.Done}, facts: told}
	methods := served(owner)
	answer := decoded[wire.FolderAnswer](t, "FolderAnswer", call(t, methods, "computer.folder.discard", "one", `{"facts":`+busy+`}`))
	if answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "4" ||
		!reflect.DeepEqual(owner.calls, []any{service.DiscardCommand{Facts: told}}) {
		t.Fatalf("%+v %+v", answer, owner.calls)
	}
	// The same ID on any effect is unknown to its caller, and nothing runs.
	for _, method := range []string{"computer.folder.discard", "computer.folder.withdraw"} {
		if out := call(t, methods, method, "one", `{"facts":`+quiet+`}`); out.Status != "refused" || out.Code != codeRepeated {
			t.Fatal(method, out.Status, out.Code)
		}
	}
	// No ID, a malformed body or an ID on a query never reaches the owner.
	for method, request := range map[string][2]string{
		"computer.folder.check":    {"", `{"workspaceId":"w"}`},
		"computer.folder.withdraw": {"two", `{"facts":` + quiet + `,"extra":1}`},
		"computer.folder.list":     {"three", `{"workspaceId":"w","relativePath":"."}`},
		"computer.folder.search":   {"", `{"workspaceId":"w","relativePath":"."}`},
	} {
		if out := call(t, methods, method, request[0], request[1]); out.Code != "invalid_ingress_request" {
			t.Fatal(method, out.Status, out.Code)
		}
	}
	if len(owner.calls) != 1 {
		t.Fatal(owner.calls)
	}
}

// Every method maps its body to one command and its result to a closed answer.
func TestWireMapsCommandsAndAnswers(t *testing.T) {
	mutation := &service.Mutation{OperationID: "operation", WorkspaceID: "workspace", ResultRetention: "durable", Redelivered: true,
		FolderWritten: capability.FolderWritten{RelativePath: "a.txt", Operation: "edit", Bytes: 7, Replacements: 1, AfterSHA256: digestOf('a')}}
	preview := &service.Preview{OperationID: "operation", WorkspaceID: "workspace", RelativePath: "a.txt", Bytes: 7,
		BeforeSHA256: digestOf('b'), ExpiresAt: "2026-12-23T10:00:00.000Z"}
	owner := &recorder{outcome: service.Outcome{Status: service.Unknown, Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"},
		mutation: mutation, preview: preview, facts: told}
	methods := served(owner)
	measured := authority.RootIdentity{Device: "1", Inode: "2"}
	chosen := service.Picked{Answer: service.PickChosen, Root: "/root", Label: "root", Identity: measured}
	picked := `{"answer":"chosen","root":"/root","label":"root","identity":{"device":"1","inode":"2"}}`
	deadline := func() string { return strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10) }
	revision := uint64(9)
	id := 0
	send := func(method, body string) *desktop.Outcome {
		id++
		operation := "op-" + strconv.Itoa(id)
		if method == "computer.folder.list" || method == "computer.folder.search" {
			operation = ""
		}
		return call(t, methods, method, operation, body)
	}

	if got := decoded[wire.FolderPickAnswer](t, "FolderPickAnswer", send("computer.folder.pick", `{"facts":`+quiet+`,"picked":`+picked+`}`)); got.Status != "unknown" ||
		*got.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || *got.DisplayPath != "/root" || *got.SelectionId != "selection" {
		t.Fatalf("%+v", got)
	}
	if got := decoded[wire.FolderAddAnswer](t, "FolderAddAnswer", send("computer.folder.add", `{"facts":`+quiet+`,"picked":`+picked+`,"access":"write"}`)); *got.WorkspaceId != "workspace" {
		t.Fatalf("%+v", got)
	}
	send("computer.folder.add", `{"facts":`+quiet+`,"selectionId":"selection"}`)
	decoded[wire.FolderAnswer](t, "FolderAnswer", send("computer.folder.check", `{"workspaceId":"w","checkId":"c"}`))
	verified := decoded[wire.FolderVerifyAnswer](t, "FolderVerifyAnswer", send("computer.folder.verify",
		`{"facts":`+busy+`,"workspaceId":"w","expectedRevision":"9","confirms":{"device":"1","inode":"2"},"runtime":"runtime"}`))
	if !verified.WritableByOthers || *verified.Drift != "device-renumbered" {
		t.Fatalf("%+v", verified)
	}
	withdrawn := decoded[wire.FolderWithdrawAnswer](t, "FolderWithdrawAnswer", send("computer.folder.withdraw", `{"facts":`+quiet+`}`))
	if !withdrawn.Settled || !withdrawn.Withdrawn || withdrawn.Vanished != 1 || !reflect.DeepEqual(withdrawn.Drifts, []string{"different-object"}) || withdrawn.Unmeasured == nil {
		t.Fatalf("%+v", withdrawn)
	}
	listed := decoded[wire.FolderListAnswer](t, "FolderListAnswer", send("computer.folder.list", `{"workspaceId":"w","relativePath":"."}`))
	if string(listed.Entries) != `["a/","b"]` || !listed.Truncated {
		t.Fatalf("%s", listed.Entries)
	}
	found := decoded[wire.FolderSearchAnswer](t, "FolderSearchAnswer", send("computer.folder.search", `{"workspaceId":"w","relativePath":".","pattern":"x"}`))
	if !found.ScanLimited || !reflect.DeepEqual(found.Matches, []wire.ComputerSearchMatch{{Path: "a", Line: "3", Text: "x", Truncated: true}}) {
		t.Fatalf("%+v", found)
	}
	if got := decoded[wire.FolderPreviewAnswer](t, "FolderPreviewAnswer", send("computer.folder.prepare", `{"facts":`+quiet+`,"workspaceId":"w"}`)); got.Preview == nil || got.Preview.Bytes != "7" {
		t.Fatalf("%+v", got)
	}
	send("computer.folder.preview", `{"workspaceId":"w","answer":"chosen","path":"/root/a.txt"}`)
	decoded[wire.FolderAnswer](t, "FolderAnswer", send("computer.folder.cancel", `{"operationId":"operation"}`))
	applied := decoded[wire.FolderMutationAnswer](t, "FolderMutationAnswer", send("computer.folder.apply",
		`{"facts":`+quiet+`,"operationId":"operation","oldText":"a","newText":"","deadlineMillis":"`+deadline()+`"}`))
	if applied.Mutation == nil || applied.Mutation.Bytes != "7" || applied.Mutation.BeforeSHA256 != nil || !applied.Mutation.Redelivered || !owner.bounded {
		t.Fatalf("%+v", applied)
	}
	result := `{"facts":` + quiet + `,"operationId":"operation","deadlineMillis":"` + deadline() + `"}`
	decoded[wire.FolderMutationAnswer](t, "FolderMutationAnswer", send("computer.folder.observe", result))
	decoded[wire.FolderAnswer](t, "FolderAnswer", send("computer.folder.acknowledge", result))

	want := []any{
		service.PickCommand{Facts: told, Picked: chosen},
		service.AddCommand{Facts: told, Picked: &chosen, Access: authority.WriteAccess},
		service.AddCommand{Facts: told, SelectionID: "selection"},
		service.CheckCommand{WorkspaceID: "w", CheckID: "c"},
		service.VerifyCommand{Facts: told, WorkspaceID: "w", ExpectedRevision: &revision, Confirms: &measured, Runtime: "runtime"},
		service.WithdrawCommand{Facts: told},
		service.ListQuery{WorkspaceID: "w", RelativePath: "."},
		service.SearchQuery{WorkspaceID: "w", RelativePath: ".", Pattern: "x"},
		service.PrepareCommand{Facts: told, WorkspaceID: "w"},
		service.PreviewCommand{WorkspaceID: "w", Answer: service.PickChosen, Path: "/root/a.txt"},
		service.CancelCommand{OperationID: "operation"},
		service.ApplyCommand{Facts: told, OperationID: "operation", OldText: "a"},
		service.ObserveQuery{Facts: told, OperationID: "operation"},
		service.AcknowledgeCommand{Facts: told, OperationID: "operation"},
	}
	if !reflect.DeepEqual(owner.calls, want) {
		t.Fatalf("%#v", owner.calls)
	}
}

// A call of an edit is bounded by its caller's deadline, at most 15 seconds away.
func TestWireRefusesAnEditWithoutADeadline(t *testing.T) {
	owner := &recorder{}
	methods := served(owner)
	for i, deadline := range []time.Time{time.Now().Add(-time.Second), time.Now().Add(20 * time.Second)} {
		body := `{"facts":` + quiet + `,"operationId":"operation","deadlineMillis":"` + strconv.FormatInt(deadline.UnixMilli(), 10) + `"}`
		for _, method := range []string{"computer.folder.observe", "computer.folder.acknowledge"} {
			if out := call(t, methods, method, method+strconv.Itoa(i), body); out.Code != "invalid_ingress_request" {
				t.Fatal(method, out.Status, out.Code)
			}
		}
	}
	if len(owner.calls) != 0 {
		t.Fatal(owner.calls)
	}
}

func TestWireNamesAreVersion4(t *testing.T) {
	first, second := NewID(), NewID()
	if !rules.Identifier(first) || !rules.Identifier(second) || first == second {
		t.Fatal(first, second)
	}
}

func digestOf(hex byte) string {
	text := make([]byte, 64)
	for i := range text {
		text[i] = hex
	}
	return string(text)
}

// A command that changes what is approved runs under the one reservation, and an
// edit as one entry; where either is refused the owner is not asked.
func TestACommandRunsUnderWhatItHolds(t *testing.T) {
	facts := `{"facts":` + quiet
	deadline := strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10)
	rows := map[string]struct{ body, shape, code string }{
		"computer.folder.add":      {facts + `,"selectionId":"selection"}`, "FolderAddAnswer", "AUTHORITY_CHANGE_IN_PROGRESS"},
		"computer.folder.verify":   {facts + `,"workspaceId":"w"}`, "FolderVerifyAnswer", "AUTHORITY_CHANGE_IN_PROGRESS"},
		"computer.folder.withdraw": {facts + `}`, "FolderWithdrawAnswer", "AUTHORITY_CHANGE_IN_PROGRESS"},
		"computer.folder.apply": {facts + `,"operationId":"operation","oldText":"a","newText":"b","deadlineMillis":"` + deadline + `"}`,
			"FolderMutationAnswer", "WORKSPACE_MUTATION_IN_PROGRESS"},
	}
	for method, row := range rows {
		owner := &recorder{outcome: service.Outcome{Status: service.Done}}
		methods := served(owner)
		call(t, methods, method, "one", row.body)
		if len(owner.calls) != 1 || owner.under != 1 || owner.held != 0 {
			t.Fatal(method, owner.calls, owner.under, owner.held)
		}
		owner.taken, owner.full = true, true
		answer := decoded[struct{ Status, Code string }](t, row.shape, call(t, methods, method, "two", row.body))
		if answer.Status != "refused" || answer.Code != row.code || len(owner.calls) != 1 {
			t.Fatal(method, answer, owner.calls)
		}
	}
}
