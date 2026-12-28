package folder

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// recorder answers every command and remembers what it was asked.
type recorder struct {
	calls    []any
	bounded  bool
	outcome  service.Outcome
	mutation *service.Mutation
	preview  *service.Preview
	entries  []string
	matches  []capability.FolderMatch
	// taken: another holds the authority; full: no edit is admitted. held counts
	// what the command runs under, asked how often one was asked for.
	taken, full        bool
	held, under, asked int
	facts              service.Facts
	// fails is what every command fails with, lost what a read of the state does.
	fails, lost error
	reads       int
}

func (a *recorder) reserve(context.Context) (func(), bool) { return a.hold(a.taken) }
func (a *recorder) enter(string) (func(), bool)            { return a.hold(a.full) }
func (a *recorder) hold(refused bool) (func(), bool) {
	a.asked++
	if refused {
		return nil, false
	}
	a.held++
	return func() { a.held-- }, true
}

func (a *recorder) note(ctx context.Context, command any) error {
	a.calls, a.under = append(a.calls, command), a.held
	_, a.bounded = ctx.Deadline()
	return a.fails
}

func (a *recorder) Discard(ctx context.Context, c service.DiscardCommand) (*service.DiscardResult, error) {
	return &service.DiscardResult{Outcome: a.outcome}, a.note(ctx, c)
}
func (a *recorder) Pick(ctx context.Context, c service.PickCommand) (*service.PickResult, error) {
	out := &service.PickResult{Outcome: a.outcome, DisplayPath: c.Picked.Root}
	if c.Picked.Root != "" {
		out.SelectionID = "selection"
	}
	return out, a.note(ctx, c)
}
func (a *recorder) Check(ctx context.Context, c service.CheckCommand) (*service.CheckResult, error) {
	return &service.CheckResult{Outcome: a.outcome}, a.note(ctx, c)
}
func (a *recorder) Withdraw(ctx context.Context, c service.WithdrawCommand) (*service.WithdrawResult, error) {
	return &service.WithdrawResult{Outcome: a.outcome, Settled: true, Drifts: []rules.Drift{rules.Different}, Vanished: 1, Withdrawn: true}, a.note(ctx, c)
}
func (a *recorder) List(ctx context.Context, q service.ListQuery) (*service.ListResult, error) {
	return &service.ListResult{Outcome: a.outcome, Entries: a.entries, Truncated: a.entries != nil}, a.note(ctx, q)
}
func (a *recorder) Search(ctx context.Context, q service.SearchQuery) (*service.SearchResult, error) {
	return &service.SearchResult{Outcome: a.outcome, Matches: a.matches, ScanLimited: a.matches != nil}, a.note(ctx, q)
}
func (a *recorder) Prepare(ctx context.Context, c service.PrepareCommand) (*service.PrepareResult, error) {
	return &service.PrepareResult{Outcome: a.outcome, Preview: a.preview, Root: "/root"}, a.note(ctx, c)
}
func (a *recorder) Preview(ctx context.Context, c service.PreviewCommand) (*service.PreviewResult, error) {
	return &service.PreviewResult{Outcome: a.outcome, Preview: a.preview}, a.note(ctx, c)
}
func (a *recorder) Cancel(ctx context.Context, c service.CancelCommand) (*service.CancelResult, error) {
	return &service.CancelResult{Outcome: a.outcome}, a.note(ctx, c)
}
func (a *recorder) Apply(ctx context.Context, c service.ApplyCommand) (*service.ApplyResult, error) {
	return &service.ApplyResult{Outcome: a.outcome, Mutation: a.mutation}, a.note(ctx, c)
}
func (a *recorder) Observe(ctx context.Context, q service.ObserveQuery) (*service.ObserveResult, error) {
	return &service.ObserveResult{Outcome: a.outcome, Mutation: a.mutation}, a.note(ctx, q)
}
func (a *recorder) Acknowledge(ctx context.Context, c service.AcknowledgeCommand) (*service.AcknowledgeResult, error) {
	return &service.AcknowledgeResult{Outcome: a.outcome}, a.note(ctx, c)
}

// told is what this process holds.
var told = service.Facts{Editing: true, Connecting: true}

// shownState is the state of every answer as the desktop reads it.
const shownState = `"state":{"sequence":"4","served":"none"}`

// served are the methods over owner, opened as boot does.
func served(t *testing.T, owner *recorder) map[string]envelope.Method {
	t.Helper()
	return servedOver(t, owner, owner, owner.enter)
}

// servedOver has its commands and its entry of an edit apart from what else
// owner holds.
func servedOver(t *testing.T, folders Commands, owner *recorder, enter func(string) (func(), bool)) map[string]envelope.Method {
	t.Helper()
	// An answer has one of the three statuses.
	if owner.outcome == (service.Outcome{}) {
		owner.outcome.Status = service.Done
	}
	server := connect.NewServer()
	New(folders, func(ctx context.Context) (*computerv1.SettingsState, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		owner.reads++
		return &computerv1.SettingsState{Sequence: "4", Served: "none"}, owner.lost
	}, Admissions{Facts: func() service.Facts { return owner.facts }, Reserve: owner.reserve, Enter: enter}).Register(server)
	opened, err := rpc.Bind(server, invocation.Name,
		computerv1connect.FolderServiceDiscardProcedure, computerv1connect.FolderServicePickProcedure,
		computerv1connect.FolderServiceCheckProcedure, computerv1connect.FolderServiceWithdrawProcedure,
		computerv1connect.FolderServiceListProcedure, computerv1connect.FolderServiceSearchProcedure,
		computerv1connect.FolderServicePrepareProcedure, computerv1connect.FolderServicePreviewProcedure,
		computerv1connect.FolderServiceCancelProcedure, computerv1connect.FolderServiceApplyProcedure,
		computerv1connect.FolderServiceObserveProcedure, computerv1connect.FolderServiceAcknowledgeProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened, fence.New().Claim)
}

func call(t *testing.T, methods map[string]envelope.Method, method, operation, body string) *envelope.Outcome {
	t.Helper()
	out, err := methods[method].Handle(context.Background(), envelope.Request{OperationID: operation, Body: []byte(body)})
	if err != nil || out == nil {
		t.Fatal(method, out, err)
	}
	return out
}

// answers checks the exact JSON of an answer.
func answers(t *testing.T, out *envelope.Outcome, want string) {
	t.Helper()
	if out.Status != "ok" || string(out.Data) != want {
		t.Fatalf("%s %s\n got %s\nwant %s", out.Status, out.Code, out.Data, want)
	}
}

func soon() string { return strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10) }

// bodies is one admitted body of every method.
func bodies() map[string]string {
	result := `{"operationId":"operation","deadlineMillis":"` + soon() + `"}`
	return map[string]string{
		"computer.folder.discard":     `{}`,
		"computer.folder.pick":        `{"picked":{"answer":"cancelled"}}`,
		"computer.folder.check":       `{"workspaceId":"w"}`,
		"computer.folder.withdraw":    `{}`,
		"computer.folder.list":        `{"workspaceId":"w","relativePath":"."}`,
		"computer.folder.search":      `{"workspaceId":"w","relativePath":".","pattern":"x"}`,
		"computer.folder.prepare":     `{"workspaceId":"w"}`,
		"computer.folder.preview":     `{"workspaceId":"w","answer":"cancelled"}`,
		"computer.folder.cancel":      `{"operationId":"operation"}`,
		"computer.folder.apply":       `{"operationId":"operation","oldText":"a","newText":"b","deadlineMillis":"` + soon() + `"}`,
		"computer.folder.observe":     result,
		"computer.folder.acknowledge": result,
	}
}

func effect(method string) bool {
	return method != "computer.folder.list" && method != "computer.folder.search"
}

func untouched(a *recorder) bool { return len(a.calls) == 0 && a.asked == 0 && a.reads == 0 }

func TestEveryMethodIsServedBesideTheOthers(t *testing.T) {
	methods := served(t, &recorder{})
	if len(methods) != len(bodies()) {
		t.Fatal(methods)
	}
	for name := range bodies() {
		if method := methods[name]; !method.Concurrent || wire.RequiresOperationID(name) != effect(name) {
			t.Error(name)
		}
	}
}

// An effect consumes its operation ID before the command and a repeated one runs
// nothing; a query takes none.
func TestEffectsAreConsumedOnce(t *testing.T) {
	owner := &recorder{outcome: service.Outcome{Status: service.Done}, facts: told}
	methods := served(t, owner)
	call(t, methods, "computer.folder.discard", "one", `{}`)
	// The same ID on any effect is unknown to its caller, and nothing runs.
	for name, body := range bodies() {
		if !effect(name) {
			continue
		}
		if out := call(t, methods, name, "one", body); out.Status != "unknown" || out.Code != codeRepeated || out.Data != nil {
			t.Fatal(name, out.Status, out.Code)
		}
	}
	// No ID, a malformed body or an ID on a query never reaches the owner.
	for name, body := range bodies() {
		wrong := "two-" + name
		if effect(name) {
			wrong = ""
		}
		for _, request := range [][2]string{{wrong, body}, {"three-" + name, `{"extra":1}`}} {
			if out := call(t, methods, name, request[0], request[1]); out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(name, out.Status, out.Code)
			}
		}
	}
	if len(owner.calls) != 1 || owner.asked != 0 || owner.reads != 1 {
		t.Fatal(owner.calls, owner.asked, owner.reads)
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, body := range bodies() {
		request := envelope.Request{Body: []byte(body)}
		if effect(name) {
			request.OperationID = "left-" + name
		}
		out, err := methods[name].Handle(gone, request)
		if out != nil || !errors.Is(err, context.Canceled) || !untouched(owner) {
			t.Fatal(name, out, err)
		}
		if request.OperationID == "" {
			continue
		}
		// Its operation ID is spent all the same.
		if out := call(t, methods, name, request.OperationID, body); out.Status != "unknown" || out.Code != codeRepeated || !untouched(owner) {
			t.Fatal(name, out.Status, out.Code)
		}
	}
}

// A failure of the owner or of the state after it is never a refusal.
func TestAFailedCommandIsNoRefusal(t *testing.T) {
	lost := errors.New("lost")
	for name, body := range bodies() {
		operation := ""
		if effect(name) {
			operation = "operation"
		}
		failing := []*recorder{{fails: lost}}
		if effect(name) {
			failing = append(failing, &recorder{lost: lost})
		}
		for _, owner := range failing {
			out, err := served(t, owner)[name].Handle(t.Context(), envelope.Request{OperationID: operation, Body: []byte(body)})
			if out != nil || !errors.Is(err, lost) || len(owner.calls) != 1 || owner.held != 0 {
				t.Fatal(name, out, err, owner.calls)
			}
		}
	}
}

// A command that changes what is approved runs under the one reservation, and an
// edit as one entry; where either is refused the owner is not asked.
func TestACommandRunsUnderWhatItHolds(t *testing.T) {
	rows := map[string]string{
		"computer.folder.withdraw": `{"status":"refused","code":"AUTHORITY_CHANGE_IN_PROGRESS",` + shownState +
			`,"settled":false,"drifts":[],"vanished":0,"withdrawn":false,"unmeasured":[]}`,
		"computer.folder.apply": `{"status":"refused","code":"WORKSPACE_MUTATION_IN_PROGRESS",` + shownState + `}`,
	}
	for method, refused := range rows {
		owner := &recorder{outcome: service.Outcome{Status: service.Done}}
		methods := served(t, owner)
		call(t, methods, method, "one", bodies()[method])
		if len(owner.calls) != 1 || owner.under != 1 || owner.held != 0 {
			t.Fatal(method, owner.calls, owner.under, owner.held)
		}
		owner.taken, owner.full = true, true
		answers(t, call(t, methods, method, "two", bodies()[method]), refused)
		if len(owner.calls) != 1 {
			t.Fatal(method, owner.calls)
		}
	}
	// No other command holds anything.
	owner := &recorder{}
	methods := served(t, owner)
	for name, body := range bodies() {
		if _, holds := rows[name]; holds {
			continue
		}
		operation := ""
		if effect(name) {
			operation = name
		}
		call(t, methods, name, operation, body)
	}
	if owner.asked != 0 || len(owner.calls) != len(bodies())-len(rows) {
		t.Fatal(owner.asked, owner.calls)
	}
}

var passed = regexp.MustCompile(`"deadlineMillis":"[0-9]+"`)

// A call of an edit is bounded by its caller's deadline, at most 15 seconds away,
// and a deadline it does not take is judged before anything else.
func TestAnEditWithoutADeadlineIsRefused(t *testing.T) {
	owner := &recorder{full: true}
	methods := served(t, owner)
	for i, deadline := range []time.Time{time.Now().Add(-time.Second), time.Now().Add(20 * time.Second)} {
		for _, method := range []string{"computer.folder.apply", "computer.folder.observe", "computer.folder.acknowledge"} {
			body := passed.ReplaceAllString(bodies()[method], `"deadlineMillis":"`+strconv.FormatInt(deadline.UnixMilli(), 10)+`"`)
			if out := call(t, methods, method, method+strconv.Itoa(i), body); out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(method, out.Status, out.Code)
			}
		}
	}
	if !untouched(owner) {
		t.Fatal(owner.calls, owner.asked, owner.reads)
	}
}

func TestEveryMethodAsksItsOwnCommand(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	names := []string{"discard", "pick", "check", "withdraw", "list", "search", "prepare", "preview", "cancel", "apply", "observe", "acknowledge"}
	for _, name := range names {
		method, operation := "computer.folder."+name, name
		if !effect(method) {
			operation = ""
		}
		call(t, methods, method, operation, bodies()[method])
	}
	var asked []string
	for _, command := range owner.calls {
		switch command.(type) {
		case service.DiscardCommand:
			asked = append(asked, "discard")
		case service.PickCommand:
			asked = append(asked, "pick")
		case service.CheckCommand:
			asked = append(asked, "check")
		case service.WithdrawCommand:
			asked = append(asked, "withdraw")
		case service.ListQuery:
			asked = append(asked, "list")
		case service.SearchQuery:
			asked = append(asked, "search")
		case service.PrepareCommand:
			asked = append(asked, "prepare")
		case service.PreviewCommand:
			asked = append(asked, "preview")
		case service.CancelCommand:
			asked = append(asked, "cancel")
		case service.ApplyCommand:
			asked = append(asked, "apply")
		case service.ObserveQuery:
			asked = append(asked, "observe")
		case service.AcknowledgeCommand:
			asked = append(asked, "acknowledge")
		}
	}
	if !slices.Equal(asked, names) {
		t.Fatal(asked)
	}
}
