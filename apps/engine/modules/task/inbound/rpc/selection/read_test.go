package selection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestTheReadRefusesBeforeAdmissionAndBoundsTheRead(t *testing.T) {
	f := newReadFixture()
	admitted := 0
	slot := f.slot(func(ctx context.Context) (time.Time, func(context.Context) error, error) {
		admitted++
		return f.granted(ctx)
	})
	method := serve(t, slot)["task.codex.selected.read"]
	call := func(request envelope.Request) *envelope.Outcome {
		t.Helper()
		out, err := method.Handle(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, request := range []envelope.Request{
		{OperationID: "effect", Body: []byte(`{}`)},
		{Body: []byte(`{"threadId":"other"}`)},
		{Body: []byte(`{"includeResult":true,"includeResult":false}`)},
		{Body: []byte(`{"includeResult":null}`)},
	} {
		if out := call(request); out.Status != "refused" || out.Code != "TASK_INPUT_INVALID" || admitted != 0 {
			t.Fatal(string(request.Body), out, admitted)
		}
	}
	for body, include := range map[string]bool{`{}`: false, `{"includeResult":true}`: true} {
		f.asked = nil
		out := call(envelope.Request{Body: []byte(body)})
		var got wire.TaskSelectedCodexReadResponse
		if out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || got.Selection != *Selection(slot) || got.Lifecycle != "completed" || got.ResultEvidence != "provider_history" {
			t.Fatal(out)
		}
		if len(f.asked) != 1 || f.asked[0] != include || !f.bounded.Equal(f.deadline) {
			t.Fatal("request or lease deadline lost", f.asked, f.bounded)
		}
	}
	f.asked, admitted = nil, 0
	//nolint:staticcheck // A caller without a context is judged like any other bad request.
	if out, err := method.Handle(nil, envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "refused" || out.Code != "TASK_INPUT_INVALID" || admitted != 0 || f.asked != nil {
		t.Fatal(out, err, admitted, f.asked)
	}
	f.answer.Snapshot = "atomic"
	if out := call(envelope.Request{Body: []byte(`{}`)}); out.Status != "unknown" || out.Code != "TASK_OBSERVATION_UNKNOWN" || out.Data != nil {
		t.Fatal("unnameable answer disclosed", out)
	}
	refused := serve(t, f.slot(func(context.Context) (time.Time, func(context.Context) error, error) {
		return time.Time{}, nil, errors.New("no lease")
	}))["task.codex.selected.read"]
	f.asked = nil
	if out, err := refused.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" || f.asked != nil {
		t.Fatal(out, err, f.asked)
	}
}

// answersOver serves the selected read of f as a slot does. A nil lease is that of
// f.
func (f *readFixture) answersOver(t *testing.T, lease error) envelope.Method {
	t.Helper()
	return serve(t, f.slot(func(context.Context) (time.Time, func(context.Context) error, error) {
		f.leases++
		return f.deadline, func(context.Context) error { f.checks++; return f.lost }, lease
	}))["task.codex.selected.read"]
}

// The table of what the method answers: every outcome with its exact body, how
// many leases it took and how often it asked the reader.
func TestTheAnswersOfTheSelectedRead(t *testing.T) {
	const selected = `{"selection":{"binding":{"provider":"codex","profileId":"profile","hostId":"codex","projectId":"project","workspaceId":"workspace",` +
		`"project":{"path":"/fixture/project","device":"1","inode":"2","gitCommonDirectory":"/fixture/project/.git"},` +
		`"writer":{"path":"/fixture/writer","device":"3","inode":"4","gitCommonDirectory":"/fixture/project/.git"},` +
		`"modelAlias":"alias","model":"model","effort":"high","configDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},` +
		`"reference":{"threadId":"thread","turnId":"turn"}},`
	const without, with = `{}`, `{"includeResult":true}`
	const refused, unavailable, unknown = "refused TASK_INPUT_INVALID ", "unavailable TASK_UNAVAILABLE ", "unknown TASK_OBSERVATION_UNKNOWN "
	fails := func(err error) func(*readFixture) { return func(f *readFixture) { f.err = err } }
	open := func(lifecycle task.Lifecycle) func(*readFixture) {
		return func(f *readFixture) { f.answer.Lifecycle, f.answer.ResultEvidence = lifecycle, "" }
	}
	text := func(text string) func(*readFixture) { return func(f *readFixture) { f.answer.Text = text } }
	for name, c := range map[string]struct {
		body, operation string
		change          func(*readFixture)
		lease           error
		want            string
		leases, asked   int
	}{
		"completed":          {body: without, want: "ok  " + selected + `"lifecycle":"completed","text":"","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":"provider_history"}`, leases: 1, asked: 1},
		"told not to":        {body: `{"includeResult":false}`, want: "ok  " + selected + `"lifecycle":"completed","text":"","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":"provider_history"}`, leases: 1, asked: 1},
		"completed, text":    {body: with, change: text("a <b> & \"c\"\n\u2028\x01\u00e9"), want: "ok  " + selected + `"lifecycle":"completed","text":"a \u003cb\u003e \u0026 \"c\"\n\u2028\u0001` + "\u00e9" + `","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":"provider_history"}`, leases: 1, asked: 1},
		"completed, no text": {body: with, want: "ok  " + selected + `"lifecycle":"completed","text":"","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":"provider_history"}`, leases: 1, asked: 1},
		// A turn that did not complete says so, without text or evidence of a result.
		"running":     {body: with, change: open(task.Running), want: "ok  " + selected + `"lifecycle":"running","text":"","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":""}`, leases: 1, asked: 1},
		"failed":      {body: without, change: open(task.Failed), want: "ok  " + selected + `"lifecycle":"failed","text":"","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":""}`, leases: 1, asked: 1},
		"interrupted": {body: without, change: open(task.Interrupted), want: "ok  " + selected + `"lifecycle":"interrupted","text":"","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":""}`, leases: 1, asked: 1},
		"needs input": {body: without, change: open(task.NeedsInput), want: "ok  " + selected + `"lifecycle":"needs_input","text":"","source":"stored","snapshot":"non_atomic","retained":false,"resultEvidence":""}`, leases: 1, asked: 1},
		// Judged before a lease is taken.
		"operation ID":   {body: without, operation: "effect", want: refused},
		"no body":        {want: refused},
		"not an object":  {body: `[]`, want: refused},
		"not JSON":       {body: `{`, want: refused},
		"another member": {body: `{"threadId":"other"}`, want: refused},
		"twice":          {body: `{"includeResult":true,"includeResult":false}`, want: refused},
		"null":           {body: `{"includeResult":null}`, want: refused},
		"not a boolean":  {body: `{"includeResult":"true"}`, want: refused},
		// The lease and the publication.
		"no lease":        {body: without, lease: errors.New("no lease"), want: unavailable, leases: 1},
		"refusing lease":  {body: without, lease: task.ErrInvalid, want: unavailable, leases: 1},
		"unknown lease":   {body: without, lease: task.ErrUnknown, want: unavailable, leases: 1},
		"lost lease":      {body: without, change: func(f *readFixture) { f.lost = task.ErrIdentity }, want: unavailable, leases: 1},
		"lost at the end": {body: without, change: func(f *readFixture) { f.during = func() { f.lost = task.ErrIdentity } }, want: unavailable, leases: 1, asked: 1},
		"other grant":     {body: without, change: func(f *readFixture) { f.published.Authority = 2 }, want: unavailable, leases: 1},
		"other turn":      {body: without, change: func(f *readFixture) { f.during = func() { f.published.Reference.TurnID = "other" } }, want: unavailable, leases: 1, asked: 1},
		// What the reader fails with.
		"invalid":     {body: without, change: fails(task.ErrInvalid), want: refused, leases: 1, asked: 1},
		"identity":    {body: without, change: fails(task.ErrIdentity), want: "refused TASK_IDENTITY_MISMATCH ", leases: 1, asked: 1},
		"state":       {body: without, change: fails(task.ErrState), want: "refused TASK_STATE_REFUSED ", leases: 1, asked: 1},
		"unavailable": {body: without, change: fails(task.ErrUnavailable), want: unavailable, leases: 1, asked: 1},
		"unsupported": {body: without, change: fails(task.ErrUnsupported), want: unavailable, leases: 1, asked: 1},
		"cancelled":   {body: without, change: fails(context.Canceled), want: "unknown TASK_REQUEST_CANCELLED ", leases: 1, asked: 1},
		"too late":    {body: without, change: fails(context.DeadlineExceeded), want: "unknown TASK_REQUEST_CANCELLED ", leases: 1, asked: 1},
		"unknown":     {body: without, change: fails(task.ErrUnknown), want: unknown, leases: 1, asked: 1},
		"private":     {body: without, change: fails(errors.New("private")), want: unknown, leases: 1, asked: 1},
		"published":   {body: without, change: fails(&thread.Failure{Code: "TASK_STATE_REFUSED"}), want: "refused TASK_STATE_REFUSED ", leases: 1, asked: 1},
		"other code":  {body: without, change: fails(&thread.Failure{Code: "TASK_NOT_FOUND"}), want: unknown, leases: 1, asked: 1},
		// An answer that breaks the seal or the wire is never a refusal.
		"nothing":         {body: without, change: func(f *readFixture) { f.nothing = true }, want: unknown, leases: 1, asked: 1},
		"unasked text":    {body: without, change: text("text"), want: unknown, leases: 1, asked: 1},
		"other thread":    {body: without, change: func(f *readFixture) { f.answer.Reference.ThreadID = "other" }, want: unknown, leases: 1, asked: 1},
		"other binding":   {body: without, change: func(f *readFixture) { f.answer.Binding.Model = "other" }, want: unknown, leases: 1, asked: 1},
		"retained":        {body: without, change: func(f *readFixture) { f.answer.Retained = true }, want: unknown, leases: 1, asked: 1},
		"no evidence":     {body: without, change: func(f *readFixture) { f.answer.ResultEvidence = "" }, want: unknown, leases: 1, asked: 1},
		"other snapshot":  {body: without, change: func(f *readFixture) { f.answer.Snapshot = "atomic" }, want: unknown, leases: 1, asked: 1},
		"other source":    {body: without, change: func(f *readFixture) { f.answer.Source = "live" }, want: unknown, leases: 1, asked: 1},
		"other lifecycle": {body: without, change: open("elsewhere"), want: unknown, leases: 1, asked: 1},
		"unknown to Task": {body: without, change: open(task.Unknown), want: unknown, leases: 1, asked: 1},
		"text too long":   {body: with, change: text(strings.Repeat("x", 65537)), want: unknown, leases: 1, asked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReadFixture()
			method := f.answersOver(t, c.lease)
			if method.Handle == nil || method.Concurrent || method.Shared || method.Settles {
				t.Fatal("another class of method")
			}
			if c.change != nil {
				c.change(f)
			}
			out, err := method.Handle(context.Background(), envelope.Request{OperationID: c.operation, Body: []byte(c.body)})
			if err != nil {
				t.Fatal(err)
			}
			if got := out.Status + " " + out.Code + " " + string(out.Data); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
			if f.leases != c.leases || len(f.asked) != c.asked {
				t.Error("leases and reads", f.leases, f.asked)
			}
			if c.asked == 1 && !f.bounded.Equal(f.deadline) {
				t.Error("the lease does not bound the read", f.bounded)
			}
		})
	}
}

// A text of the largest size is still an answer, and one that is not valid text is
// answered with a mark for every byte that is not.
func TestTheSelectedReadCarriesItsText(t *testing.T) {
	for given, want := range map[string]string{
		strings.Repeat("x", 65536): strings.Repeat("x", 65536),
		"a\xff\xfeb":               "a\ufffd\ufffdb",
	} {
		f := newReadFixture()
		f.answer.Text = given
		out, err := f.answersOver(t, nil).Handle(context.Background(), envelope.Request{Body: []byte(`{"includeResult":true}`)})
		var got wire.TaskSelectedCodexReadResponse
		if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || got.Text != want {
			t.Fatal(out.Status, out.Code, err, len(got.Text))
		}
	}
}

// A caller that left is refused as unavailable, and nothing of its answer is shown.
func TestTheSelectedReadOfACallerThatLeft(t *testing.T) {
	f := newReadFixture()
	ctx, leave := context.WithCancel(context.Background())
	method := f.answersOver(t, context.Canceled)
	leave()
	if out, err := method.Handle(ctx, envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" || out.Data != nil || f.asked != nil {
		t.Fatal(out, err, f.asked)
	}
	f = newReadFixture()
	ctx, leave = context.WithCancel(context.Background())
	f.during = func() { leave(); f.err = ctx.Err() }
	if out, err := f.answersOver(t, nil).Handle(ctx, envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "unknown" || out.Code != "TASK_REQUEST_CANCELLED" || out.Data != nil {
		t.Fatal(out, err)
	}
}
