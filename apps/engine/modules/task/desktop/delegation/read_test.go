package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/contracts/thread"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type readFixture struct {
	published peer.SelectedPublication
	answer    client.SelectedThread
	deadline  time.Time
	bounded   time.Time
	asked     []bool
	// err and nothing replace the answer, during runs in the read, and lost is what
	// the lease says of itself.
	err, lost      error
	nothing        bool
	during         func()
	leases, checks int
}

func newReadFixture() *readFixture {
	root := task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}
	writer := task.Root{Path: "/fixture/writer", Device: "3", Inode: "4", GitCommonDirectory: "/fixture/project/.git"}
	binding := task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "codex", ProjectID: "project", WorkspaceID: "workspace", Project: root, Writer: writer, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)}
	reference := task.Reference{ThreadID: "thread", TurnID: "turn"}
	return &readFixture{
		published: peer.SelectedPublication{Authority: 1, Binding: binding, Reference: reference},
		answer:    client.SelectedThread{Binding: binding, Reference: reference, Lifecycle: task.Completed, Source: "stored", Snapshot: "non_atomic", ResultEvidence: "provider_history"},
		deadline:  time.Now().Add(time.Hour),
	}
}

func (f *readFixture) owner(context.Context) (peer.SelectedPublication, error) {
	return f.published, nil
}

func (f *readFixture) ReadSelected(ctx context.Context, include bool) (*client.SelectedThread, error) {
	f.bounded, _ = ctx.Deadline()
	f.asked = append(f.asked, include)
	if f.during != nil {
		f.during()
	}
	if f.err != nil || f.nothing {
		return nil, f.err
	}
	out := f.answer
	return &out, nil
}

func (f *readFixture) admit(context.Context) (peer.SelectedLease, error) {
	return peer.SelectedLease{Deadline: f.deadline, Current: func(context.Context) error { return nil }}, nil
}

func (f *readFixture) seal(t *testing.T) *SealedRead {
	t.Helper()
	sealed, err := SealRead(context.Background(), "codex", f, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func TestSealReadNamesEveryBindingFieldOrNothing(t *testing.T) {
	f := newReadFixture()
	want := wire.TaskSelectedCodexReadSelection{Binding: wire.TaskBinding{Provider: "codex", ProfileId: "profile", HostId: "codex", ProjectId: "project", WorkspaceId: "workspace",
		Project:    wire.TaskRoot{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"},
		Writer:     wire.TaskRoot{Path: "/fixture/writer", Device: "3", Inode: "4", GitCommonDirectory: "/fixture/project/.git"},
		ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)},
		Reference: wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}}
	if got := f.seal(t).Selection(); got != want {
		t.Fatal(got)
	}
	for name, change := range map[string]func(*readFixture){
		"unnameable": func(f *readFixture) { f.published.Reference.ThreadID = "" },
		"provider":   func(f *readFixture) { f.published.Binding.Provider = task.Claude },
	} {
		f := newReadFixture()
		change(f)
		if sealed, err := SealRead(context.Background(), "codex", f, f.owner); sealed != nil || err != task.ErrUnavailable {
			t.Fatal(name, sealed, err)
		}
	}
	if sealed, err := SealRead(context.Background(), "other", f, f.owner); sealed != nil || err != task.ErrUnavailable {
		t.Fatal(sealed, err)
	}
}

func TestSealedReadMethodRefusesBeforeAdmissionAndBoundsTheRead(t *testing.T) {
	f := newReadFixture()
	sealed := f.seal(t)
	admitted := 0
	method := sealed.Method(func(ctx context.Context) (peer.SelectedLease, error) {
		admitted++
		return f.admit(ctx)
	})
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
		if out.Status != "ok" || json.Unmarshal(out.Data, &got) != nil || got.Selection != sealed.Selection() || got.Lifecycle != "completed" || got.ResultEvidence != "provider_history" {
			t.Fatal(out)
		}
		if len(f.asked) != 1 || f.asked[0] != include || !f.bounded.Equal(f.deadline) {
			t.Fatal("request or lease deadline lost", f.asked, f.bounded)
		}
	}
	f.answer.Snapshot = "atomic"
	if out := call(envelope.Request{Body: []byte(`{}`)}); out.Status != "unknown" || out.Code != "TASK_OBSERVATION_UNKNOWN" || out.Data != nil {
		t.Fatal("unnameable answer disclosed", out)
	}
	refused := sealed.Method(func(context.Context) (peer.SelectedLease, error) {
		return peer.SelectedLease{}, errors.New("no lease")
	})
	f.asked = nil
	if out, err := refused.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" || f.asked != nil {
		t.Fatal(out, err, f.asked)
	}
}

// An absent or unsealable read registers nothing and names nothing, without an
// error.
func TestHostReadRegistersNothingWhenItCannotBeSealed(t *testing.T) {
	f := newReadFixture()
	lease := func(context.Context) (time.Time, func(context.Context) error, error) {
		t.Fatal("an unsealed read admitted a lease")
		return time.Time{}, nil, nil
	}
	var absent *HostRead
	for name, read := range map[string]*HostRead{"absent": absent, "other host": {HostID: "other", Reader: f}, "no reader": {HostID: "codex"}} {
		if methods, selected := read.Methods(context.Background(), f.owner, lease); methods != nil || selected != nil {
			t.Fatal(name, methods, selected)
		}
	}
	unpublished := func(context.Context) (peer.SelectedPublication, error) {
		return peer.SelectedPublication{}, task.ErrUnavailable
	}
	if methods, selected := (&HostRead{HostID: "codex", Reader: f}).Methods(context.Background(), unpublished, lease); methods != nil || selected != nil {
		t.Fatal("unpublished", methods, selected)
	}
}

func TestHostReadServesTheSealedReadUnderOneLeasePerCall(t *testing.T) {
	f := newReadFixture()
	leases, current := 0, 0
	var refusal error
	methods, selected := (&HostRead{HostID: "codex", Reader: f}).Methods(context.Background(), f.owner, func(context.Context) (time.Time, func(context.Context) error, error) {
		leases++
		return f.deadline, func(context.Context) error { current++; return nil }, refusal
	})
	method := methods["task.codex.selected.read"]
	if selected == nil || *selected != f.seal(t).Selection() || len(methods) != 1 || method.Handle == nil || leases != 0 {
		t.Fatal("sealed read", methods, selected, leases)
	}
	for call := 1; call <= 2; call++ {
		out, err := method.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
		if err != nil || out.Status != "ok" || leases != call || current != 2*call || !f.bounded.Equal(f.deadline) {
			t.Fatal("lease", call, out, err, leases, current, f.bounded)
		}
	}
	f.asked, refusal = nil, errors.New("no lease")
	if out, err := method.Handle(context.Background(), envelope.Request{Body: []byte(`{}`)}); err != nil || out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" || f.asked != nil {
		t.Fatal("a refused lease reached the reader", out, err, f.asked)
	}
}

// answersOver serves the selected read of f as a slot does. A nil lease is that of
// f.
func (f *readFixture) answersOver(t *testing.T, lease error) envelope.Method {
	t.Helper()
	methods, _ := (&HostRead{HostID: "codex", Reader: f}).Methods(context.Background(), f.owner, func(context.Context) (time.Time, func(context.Context) error, error) {
		f.leases++
		return f.deadline, func(context.Context) error { f.checks++; return f.lost }, lease
	})
	return methods["task.codex.selected.read"]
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
		// The wire admits no empty evidence, which is what these have: a turn that did
		// not complete is unknown.
		"running":     {body: with, change: open(task.Running), want: unknown, leases: 1, asked: 1},
		"failed":      {body: without, change: open(task.Failed), want: unknown, leases: 1, asked: 1},
		"interrupted": {body: without, change: open(task.Interrupted), want: unknown, leases: 1, asked: 1},
		"needs input": {body: without, change: open(task.NeedsInput), want: unknown, leases: 1, asked: 1},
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
