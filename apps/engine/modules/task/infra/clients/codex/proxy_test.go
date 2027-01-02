package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSourceOnlyConnectionEpochChangeFencesBeforeMutation(t *testing.T) {
	c, f := newFixture(t)
	f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
		if q.method == "model/list" {
			raw, _ := json.Marshal(map[string]any{
				"method": "account/updated",
				"params": map[string]any{},
			})
			return fixtureSend(conn, 1, raw)
		}
		return nil
	}
	r, _ := c.Create(context.Background(), dispatch(c.selection, "changed-epoch"), func(task.Reference) error { t.Fatal("epoch change published lineage"); return nil })
	if r.State != task.Rejected || len(f.seen("thread/start")) != 0 {
		t.Fatal("changed epoch allowed effect")
	}
}
func TestAccountNotices(t *testing.T) {
	for _, tc := range []struct {
		name    string
		method  string
		params  string
		changed bool
	}{
		{"same owner, route known", "account/updated", `{"authMode":"chatgpt","reason":"workspaceRoutingReady"}`, false},
		{"no reason", "account/updated", `{"authMode":"chatgpt","reason":null}`, true},
		{"unknown reason", "account/updated", `{"reason":"unknown"}`, true},
		{"reason of another kind", "account/updated", `{"reason":1}`, true},
		{"reason twice", "account/updated", `{"reason":"unknown","reason":"workspaceRoutingReady"}`, true},
		{"no params", "account/updated", ``, true},
		{"signed in", "account/login/completed", `{"reason":"workspaceRoutingReady"}`, true},
		{"another notice", "account/rateLimits/updated", `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := accountChanged(tc.method, json.RawMessage(tc.params)); got != tc.changed {
				t.Fatal(got)
			}
		})
	}
}

func TestCreateGoesOnAfterTheRouteNotice(t *testing.T) {
	c, f := newFixture(t)
	f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
		if q.method != "model/list" && q.method != "thread/start" && q.method != "turn/start" {
			return nil
		}
		raw, _ := json.Marshal(map[string]any{
			"method": "account/updated",
			"params": map[string]any{
				"authMode": "chatgpt",
				"planType": "pro",
				"reason":   "workspaceRoutingReady",
			},
		})
		return fixtureSend(conn, 1, raw)
	}
	r, err := c.Create(context.Background(), dispatch(c.selection, "route-known"), func(task.Reference) error { return nil })
	if err != nil || r.State != task.Known || len(f.seen("turn/start")) != 1 {
		t.Fatal(r, err)
	}
}
func TestSourceOnlySharedConsentIsUnanswered(t *testing.T) {
	for _, method := range []string{"item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput", "mcpServer/elicitation/request", "execCommandApproval", "applyPatchApproval"} {
		t.Run(method, func(t *testing.T) {
			c, f := newFixture(t)
			f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
				if q.method == "model/list" {
					raw, _ := json.Marshal(map[string]any{
						"id":     "unowned-consent",
						"method": method,
						"params": map[string]any{},
					})
					return fixtureSend(conn, 1, raw)
				}
				return nil
			}
			// The peer accepts only actual client method requests, so an error/answer
			// to consent would close it before the project catalogue can complete.
			if caps, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !caps.Create {
				t.Fatalf("consent answered or blocked reader: %+v %v", caps, err)
			}
		})
	}
}
func TestSourceOnlyUnownedServerRequestGetsNoApproval(t *testing.T) {
	c, f := newFixture(t)
	answered := false
	f.beforeReply = func(q fixtureRequest, conn net.Conn, r *bufio.Reader) error {
		if q.method != "model/list" {
			return nil
		}
		raw, _ := json.Marshal(map[string]any{
			"id":     "unowned-tool",
			"method": "item/tool/call",
			"params": map[string]any{},
		})
		if err := fixtureSend(conn, 1, raw); err != nil {
			return err
		}
		_, reply, err := fixtureRead(r)
		if err != nil {
			return err
		}
		m, err := parse(reply)
		if err != nil {
			return err
		}
		e, ok := object(m, "error")
		answered = equals(m, "id", "unowned-tool") && ok && string(e["code"]) == "-32601"
		return nil
	}
	if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !answered {
		t.Fatal("unsupported request response missing or not exact")
	}
}
func TestSourceOnlyPingUsesMaskedPong(t *testing.T) {
	c, f := newFixture(t)
	pong := false
	f.beforeReply = func(q fixtureRequest, conn net.Conn, r *bufio.Reader) error {
		if q.method != "model/list" {
			return nil
		}
		if err := fixtureSend(conn, 9, []byte("fixture-ping")); err != nil {
			return err
		}
		op, raw, err := fixtureRead(r)
		pong = op == 10 && string(raw) == "fixture-ping"
		return err
	}
	if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !pong {
		t.Fatal("ping handling failed")
	}
}

func TestMethodAllowlistAndMutationClassification(t *testing.T) {
	for _, m := range []string{"initialize", "model/list", "project/list", "thread/start", "thread/resume", "turn/start", "turn/steer", "turn/interrupt", "thread/read", "thread/turns/list", "thread/items/list"} {
		if !allowed(m) {
			t.Fatalf("%s refused", m)
		}
	}
	for _, m := range []string{"", "thread/delete", "account/read", "turn/cancel"} {
		if allowed(m) {
			t.Fatalf("%s allowed", m)
		}
	}
	for _, m := range []string{"thread/start", "thread/resume", "turn/start", "turn/steer", "turn/interrupt"} {
		if !mutationMethod(m) {
			t.Fatalf("%s is a mutation", m)
		}
	}
	for _, m := range []string{"thread/read", "initialize", "model/list"} {
		if mutationMethod(m) {
			t.Fatalf("%s is not a mutation", m)
		}
	}
}

func TestConsentMethodsAndRPCIdentifiers(t *testing.T) {
	if !consent("applyPatchApproval") || consent("item/tool/call") || consent("") {
		t.Fatal("consent classification")
	}
	for _, id := range []string{`"abc"`, `7`, `-9007199254740991`} {
		if !rpcID(json.RawMessage(id)) {
			t.Fatalf("%s refused", id)
		}
	}
	for _, id := range []string{`9007199254740992`, `1.5`, `null`, `{}`, `""`, `"a b"`} {
		if rpcID(json.RawMessage(id)) {
			t.Fatalf("%s accepted", id)
		}
	}
}

// A selection that only stops, over the controlled pipe.

// newStopOnlyFixture is a client of such a selection over a turn in status.
func newStopOnlyFixture(t *testing.T, status *string) (*Client, *pipeFixture) {
	t.Helper()
	s := testSelection()
	s.StopOnly = true
	f := &pipeFixture{selection: s}
	f.valid.Store(true)
	f.handle = func(q fixtureRequest) (any, bool) {
		v, drop := cancelResponse(f, q)
		if q.method == "thread/turns/list" {
			v.(map[string]any)["data"].([]any)[0].(map[string]any)["status"] = *status
		}
		return v, drop
	}
	c, err := New(Options{
		Selection:       s,
		Interrupt:       interruptQualification(s),
		Boundary:        f,
		Now:             func() time.Time { return s.GrantedAt.Add(time.Minute) },
		Recheck:         func(context.Context, task.Binding) error { return nil },
		RecheckDispatch: fixtureDispatchCheck,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c, f
}

func TestSourceOnlyAStopOnlySelectionTakesNoProofThatStartsATurn(t *testing.T) {
	s := testSelection()
	s.StopOnly = true
	for name, mutate := range map[string]func(*Options){
		"follow-up": func(o *Options) { o.Followup = followupQualification(s) },
		"message":   func(o *Options) { o.Message = messageQualification(s) },
	} {
		o := Options{
			Selection: s,
			Boundary:  &pipeFixture{selection: s},
			Now:       time.Now,
			Recheck:   func(context.Context, task.Binding) error { return nil },
		}
		mutate(&o)
		if c, err := New(o); c != nil || !errors.Is(err, domain.ErrInvalid) {
			t.Fatal(name, c, err)
		}
	}
}

func TestSourceOnlyAStopOnlySelectionStartsSteersAndReadsNothing(t *testing.T) {
	ctx := context.Background()
	status := "completed"
	c, f := newStopOnlyFixture(t, &status)
	caps, err := c.Supports(ctx, c.selection.Binding)
	if err != nil || caps != (task.Capabilities{Cancel: true}) {
		t.Fatal(caps, err)
	}
	progress := func(task.Reference) error { t.Error("unstarted lineage"); return nil }
	if r, _ := c.Create(ctx, dispatch(c.selection, "create"), progress); r.State != task.Rejected {
		t.Fatal("create", r)
	}
	if r, _ := c.Continue(ctx, followupDispatch(c.selection, "continue"), progress); r.State != task.Rejected {
		t.Fatal("continue", r)
	}
	if r, err := c.Message(ctx, messageDispatch(c.selection, "steer"), progress); r.State != task.Rejected || !errors.Is(err, domain.ErrUnsupported) {
		t.Fatal("message", r, err)
	}
	// Where a turn stands is told, but not what it answered.
	if seen, err := c.Observe(ctx, clientport.ObserveParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	}); !errors.Is(err, domain.ErrUnknown) || seen.Result != "" {
		t.Fatal("a final answer was read", seen, err)
	}
	if got, err := c.Evidence(ctx, clientport.EvidenceParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	}); err == nil {
		t.Fatal("evidence was read", got)
	}
	if turn, err := c.FindNewTurn(ctx, clientport.FindNewTurnParams{
		Binding:   c.selection.Binding,
		Known:     completeRef(),
		MessageID: "lost",
	}); turn != nil || err == nil {
		t.Fatal("a transcript was searched", turn)
	}
	// The wire itself takes none of these, whoever asks the connection.
	for _, method := range []string{"thread/start", "thread/resume", "turn/start", "turn/steer", "thread/items/list", "model/list", "project/list"} {
		if _, err := c.connection.requestChecked(ctx, method, map[string]any{}, func() error { return nil }); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(method, err)
		}
		if len(f.seen(method)) != 0 {
			t.Fatal("sent", method)
		}
	}
	status = "inProgress"
	if seen, err := c.Observe(ctx, clientport.ObserveParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	}); err != nil || seen.Lifecycle != task.Running || seen.Result != "" {
		t.Fatal(seen, err)
	}
	r, err := c.Cancel(ctx, cancelDispatch(c.selection, "stop"), func(task.Reference) error { return nil })
	if err != nil || r.State != task.Known || !r.CancelRequested || len(f.seen("turn/interrupt")) != 1 || f.launches.Load() != 1 {
		t.Fatal(r, err)
	}
	status = "interrupted"
	if seen, err := c.Observe(ctx, clientport.ObserveParams{
		Binding: c.selection.Binding,
		At:      completeRef(),
	}); err != nil || seen.Lifecycle != task.Interrupted {
		t.Fatal(seen, err)
	}
}

// A turn is stopped whatever Codex lists by now and wherever its thread says it
// works. Another thread, or another turn of it, is not.
func TestSourceOnlyAStopNeedsNoListAndTheExactThreadAndTurn(t *testing.T) {
	status := "inProgress"
	for name, tc := range map[string]struct {
		field   string
		value   string
		stopped bool
	}{
		"as it was":       {"", "", true},
		"another project": {"projectId", "other", true},
		"another folder":  {"cwd", "/fixture/moved", true},
		"another model":   {"model", "other", true},
		"another thread":  {"id", "thread-other", false},
		"another turn":    {"turn", "turn-other", false},
	} {
		c, f := newStopOnlyFixture(t, &status)
		handle := f.handle
		f.handle = func(q fixtureRequest) (any, bool) {
			v, drop := handle(q)
			switch {
			case q.method == "thread/read" && tc.field != "" && tc.field != "turn":
				v.(map[string]any)["thread"].(map[string]any)[tc.field] = tc.value
			case q.method == "thread/turns/list" && tc.field == "turn":
				v.(map[string]any)["data"].([]any)[0].(map[string]any)["id"] = tc.value
			}
			return v, drop
		}
		r, err := c.Cancel(context.Background(), cancelDispatch(c.selection, "stop"), func(task.Reference) error { return nil })
		if err != nil || (r.State == task.Known) != tc.stopped || (len(f.seen("turn/interrupt")) == 1) != tc.stopped {
			t.Fatal(name, r, err)
		}
		if len(f.seen("model/list"))+len(f.seen("project/list")) != 0 {
			t.Fatal(name, "a list was asked for")
		}
	}
}

// The turn of another binding is refused by the client as under any selection.
func TestSourceOnlyAStopOnlySelectionReachesItsBindingAlone(t *testing.T) {
	status := "inProgress"
	c, f := newStopOnlyFixture(t, &status)
	for name, change := range map[string]func(*task.Binding){
		"writer": func(b *task.Binding) { b.Writer.Path = "/fixture/other" },
		"model":  func(b *task.Binding) { b.Model = "other" },
		"host":   func(b *task.Binding) { b.HostID = "other" },
	} {
		d := cancelDispatch(c.selection, "stop-"+strings.ReplaceAll(name, " ", "-"))
		change(&d.Intent.Binding)
		r, _ := c.Cancel(context.Background(), d, func(task.Reference) error { return nil })
		if r.State != task.Rejected || len(f.seen("turn/interrupt")) != 0 {
			t.Fatal(name, r)
		}
		if _, err := c.Observe(context.Background(), clientport.ObserveParams{
			Binding: d.Intent.Binding,
			At:      completeRef(),
		}); !errors.Is(err, domain.ErrIdentity) {
			t.Fatal(name, err)
		}
	}
}

// Only the answer to the open request is a page too large to be read. Another
// message over the bound ends the connection as well, and proves nothing of the
// turn that was read.
func TestSourceOnlyAMessageOverTheBoundIsAPageOnlyAsTheOpenAnswer(t *testing.T) {
	body := strings.Repeat("x", maxMessageBytes)
	for name, tc := range map[string]struct {
		message    func(id string) string
		unreadable bool
	}{
		"the open answer":  {func(id string) string { return `{"id":` + id + `,"result":{"data":"` + body + `"}}` }, true},
		"another answer":   {func(string) string { return `{"id":99999,"result":{"data":"` + body + `"}}` }, false},
		"an error":         {func(id string) string { return `{"id":` + id + `,"error":{"message":"` + body + `"}}` }, false},
		"a server request": {func(id string) string { return `{"id":` + id + `,"method":"item/tool/call","params":"` + body + `"}` }, false},
		"a notification":   {func(string) string { return `{"method":"item/completed","params":"` + body + `"}` }, false},
		"one that names the open request inside": {func(id string) string {
			return `{"method":"item/completed","params":{"id":` + id + `,"result":"` + body + `"}}`
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newFixture(t)
			f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
				if q.method != "thread/items/list" {
					return nil
				}
				if err := fixtureSend(conn, 1, []byte(tc.message(string(q.id)))); err != nil {
					return err
				}
				return errors.New("the message took the place of the answer")
			}
			seen, err := c.Observe(context.Background(), clientport.ObserveParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			})
			if tc.unreadable {
				if err != nil || !seen.Unreadable || seen.Lifecycle != task.Completed || seen.Result != "" {
					t.Fatal("the page too large was not told", seen, err)
				}
			} else if err == nil || seen.Unreadable {
				t.Fatal("another message was read as the page", seen, err)
			}
			if !c.connection.lost.Load() {
				t.Fatal("the bound no longer ends the connection")
			}
		})
	}
}
