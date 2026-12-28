package policy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// owner answers as the service would and keeps what was asked.
type owner struct {
	// recorded and published are the last command of each kind.
	recorded  *service.RecordCommand
	published *service.PublishCommand
	t         *testing.T
	asked     []string
	outcome   service.Outcome
	quiet     bool
}

func (o *owner) Record(_ context.Context, c service.RecordCommand) (*service.RecordResult, error) {
	o.recorded = &c
	return &service.RecordResult{Outcome: o.outcome}, nil
}

func (o *owner) Publish(_ context.Context, c service.PublishCommand) (*service.PublishResult, error) {
	o.asked, o.published = append(o.asked, "publish"), &c
	return &service.PublishResult{Outcome: o.outcome}, nil
}

func (o *owner) Unproven(_ context.Context, q service.UnprovenQuery) (*service.UnprovenResult, error) {
	if q.Document == nil {
		return &service.UnprovenResult{}, nil
	}
	return &service.UnprovenResult{Codex: &settings.Codex{ExecutablePath: "/x/codex", ExecutableSHA256: strings.Repeat("a", 64)}}, nil
}

func (o *owner) Snapshot(context.Context, service.SnapshotQuery) (*service.SnapshotResult, error) {
	return &service.SnapshotResult{Error: "SETTINGS_CORRUPT", Sequence: 9, Served: peer.Served{Kind: peer.ServedNone}}, nil
}

func (o *owner) StopRestores(context.Context, service.StopRestoresCommand) (*service.StopRestoresResult, error) {
	o.asked = append(o.asked, "stop restores")
	return &service.StopRestoresResult{}, nil
}

func (o *owner) Quiesce(context.Context, service.QuiesceCommand) (*service.QuiesceResult, error) {
	o.quiet = true
	return &service.QuiesceResult{}, nil
}

func (o *owner) Next(ctx context.Context, q service.NextQuery) (*service.NextResult, error) {
	o.asked = append(o.asked, fmt.Sprintf("next %d %t", q.After, q.Settled))
	if _, limited := ctx.Deadline(); !limited {
		o.t.Error("a wait without an end")
	}
	if o.quiet || q.Settled {
		return &service.NextResult{Quiet: o.quiet, Unsettled: q.Settled}, nil
	}
	return &service.NextResult{SnapshotResult: service.SnapshotResult{Document: kept(o.t, ""), Sequence: q.After + 1,
		Served: peer.Served{Kind: peer.ServedNone}}}, nil
}

func call(t *testing.T, d Document, method, operation, body string) (*envelope.Outcome, wire.SettingsDocumentAnswer) {
	t.Helper()
	outcome, err := d.Methods()[method].Handle(t.Context(), envelope.Request{OperationID: operation, Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	var answer wire.SettingsDocumentAnswer
	if outcome.Status == "ok" && method != "computer.settings.document.next" {
		if err := envelope.ValidateValue("SettingsDocumentAnswer", json.RawMessage(outcome.Data)); err != nil {
			t.Fatalf("%s: %v\n%s", method, err, outcome.Data)
		}
		if err := json.Unmarshal(outcome.Data, &answer); err != nil {
			t.Fatal(err)
		}
	}
	return outcome, answer
}

func TestDocumentMethods(t *testing.T) {
	document := kept(t, "")
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Document: document, Sequence: 3}}
	o.outcome.Served = peer.Served{Kind: peer.ServedNone}
	d := Document{Owner: o, Claim: Lifetime()}

	_, answer := call(t, d, "computer.settings.document.change", "op-change", `{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}`)
	if answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "3" || answer.State.Document == nil ||
		answer.State.Error != nil || answer.State.Served != "none" ||
		o.recorded == nil || o.recorded.Kind != "visitStep" || string(o.recorded.Input) != `{"step":"chatgpt"}` || o.recorded.Revision != nil {
		t.Fatalf("a change: %+v", answer)
	}
	// The document is its own bytes, not text escaped into the frame.
	sent, err := base64.StdEncoding.Strict().DecodeString(*answer.State.Document)
	if err != nil || string(sent) != string(domain.Compact(document)) {
		t.Fatal("the document on the wire", err)
	}
	o.outcome = service.Outcome{Status: service.Unknown, Code: "SETTINGS_WRITE_FAILED", Sequence: 4, SourceChanged: true,
		Error: "SETTINGS_CORRUPT", Served: peer.Served{Kind: peer.ServedNone}}
	_, answer = call(t, d, "computer.settings.document.change", "op-lost", `{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}`)
	if answer.Status != "unknown" || !*answer.SourceChanged || answer.State.Document != nil || *answer.State.Error != "SETTINGS_CORRUPT" {
		t.Fatalf("a lost write: %+v", answer)
	}
	call(t, d, "computer.settings.document.publish", "op-publish", `{}`)
	if o.published.Withheld || o.published.Unanswered != nil || o.published.Measured != nil {
		t.Fatalf("a bare publication: %+v", o.published)
	}
	call(t, d, "computer.settings.document.publish", "op-left", `{"withheld":true,"measured":"","unanswered":[{"kind":"commands","now":"n","input":"{}"}]}`)
	if left := o.published; !left.Withheld || left.Measured == nil || len(left.Unanswered) != 1 || left.Unanswered[0].Kind != "commands" ||
		left.Unanswered[0].Now != "n" || string(left.Unanswered[0].Input) != `{}` {
		t.Fatalf("what a publication carries: %+v", left)
	}
	o.asked = o.asked[:1]

	o.outcome = service.Outcome{Status: service.Done, Document: document, Sequence: 5,
		Served: peer.Served{Kind: peer.ServedGranted, Publication: &connector.Publication{Fence: "4", StoreRevision: "6",
			SettingsRevision: "5", Generation: "2", ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publication"}}}
	_, answer = call(t, d, "computer.settings.document.publish", "op-granted", `{}`)
	if answer.State.Served != "granted" || answer.State.Publication == nil || answer.State.Publication.Fence != "4" ||
		answer.State.Publication.PublishOperationId != "publication" {
		t.Fatalf("served in the answer: %+v", answer.State)
	}

	deadline := envelope.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli()))
	outcome, _ := call(t, d, "computer.settings.document.next", "", `{"after":"5","deadlineMillis":"`+deadline+`"}`)
	var state wire.SettingsDocumentState
	if err := json.Unmarshal(outcome.Data, &state); err != nil || state.Sequence != "6" || state.Unproven == nil || state.Unproven.ExecutablePath != "/x/codex" {
		t.Fatalf("the next state: %+v %v", state, err)
	}
	want := "publish,publish,next 5 false"
	if got := strings.Join(o.asked, ","); got != want {
		t.Fatalf("asked %q", got)
	}
	if outcome, _ := call(t, d, "computer.settings.document.next", "", `{"after":"5","settled":true,"deadlineMillis":"`+deadline+`"}`); outcome.Status != "unavailable" ||
		outcome.Code != "settings_document_unsettled" {
		t.Fatalf("nothing settled: %+v", outcome)
	}
	// An effect needs its operation identity, and a read takes none.
	o.quiet = true
	deadline = envelope.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli()))
	if outcome, _ := call(t, d, "computer.settings.document.next", "", `{"after":"6","deadlineMillis":"`+deadline+`"}`); outcome.Code != "settings_document_quiet" {
		t.Fatalf("a quiet owner: %+v", outcome)
	}
	for method, operation := range map[string]string{"computer.settings.document.change": "", "computer.settings.document.next": "op"} {
		if outcome, _ := call(t, d, method, operation, `{}`); outcome.Code != "invalid_ingress_request" {
			t.Errorf("%s was admitted: %+v", method, outcome)
		}
	}
}

// blocked holds the first publication until the second has been answered.
type blocked struct {
	owner
	entered, release chan struct{}
	publications     atomic.Int32
}

func (b *blocked) Publish(context.Context, service.PublishCommand) (*service.PublishResult, error) {
	b.publications.Add(1)
	close(b.entered)
	<-b.release
	return &service.PublishResult{Outcome: service.Outcome{Status: service.Done, Sequence: 2}}, nil
}

// An effect's operation identity is consumed before the effect, for every
// method that has one. A repeated one reaches no owner and is answered with its
// own code, which says nothing about what the first did.
func TestDocumentEffectsAreAdmittedOnce(t *testing.T) {
	bodies := map[string]string{
		"computer.settings.document.change":  `{"kind":"rename","now":"","input":"{\"name\":\"A\"}"}`,
		"computer.settings.document.publish": `{}`,
	}
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Sequence: 3, Served: peer.Served{Kind: peer.ServedNone}}}
	d := Document{Owner: o, Claim: Lifetime()}
	methods := d.Methods()
	handle := func(method, operation, request string) *envelope.Outcome {
		out, err := methods[method].Handle(t.Context(), envelope.Request{RequestID: request, OperationID: operation, Body: []byte(bodies[method])})
		if err != nil {
			t.Fatal(method, err)
		}
		return out
	}
	for method := range bodies {
		operation := "once-" + method
		if out := handle(method, operation, "first"); out.Status != "ok" {
			t.Fatal(method, out)
		}
		o.asked, o.recorded = nil, nil
		if out := handle(method, operation, "second"); out.Status != "refused" || out.Code != "settings_document_repeated" ||
			len(o.asked) != 0 || o.recorded != nil {
			t.Fatal("repeated", method, out, o.asked)
		}
	}

	// The second arrives while the first is still at work.
	held := &blocked{entered: make(chan struct{}), release: make(chan struct{})}
	d = Document{Owner: held, Claim: Lifetime()}
	methods = d.Methods()
	first := make(chan *envelope.Outcome)
	go func() { first <- handle("computer.settings.document.publish", "once", "first") }()
	<-held.entered
	second := handle("computer.settings.document.publish", "once", "second")
	close(held.release)
	if out := <-first; out.Status != "ok" || second.Code != "settings_document_repeated" || held.publications.Load() != 1 {
		t.Fatal("concurrent", out, second, held.publications.Load())
	}
}

func TestRetireQuiescesTheOwner(t *testing.T) {
	o := &owner{t: t}
	if err := (&Document{Owner: o}).Retire(); err != nil || !o.quiet || !slices.Equal(o.asked, []string{"stop restores"}) {
		t.Fatal(err)
	}
}

// The state is the one read of this document that waits in a lane of its own.
func TestOnlyTheNextStateHasALane(t *testing.T) {
	for name, method := range (Document{}).Methods() {
		want := envelope.Lane{}
		if name == "computer.settings.document.next" {
			want = envelope.Lane{Name: "settings", Body: "SettingsDocumentNext"}
		}
		if method.Lane != want {
			t.Error(name, method.Lane)
		}
	}
}

// What the owner holds travels with its state, and only where it holds anything.
func TestAStateCarriesWhatIsHeld(t *testing.T) {
	none := peer.Served{Kind: peer.ServedNone}
	held := "SETTINGS_SAVED_ACCESS_HELD"
	d := Document{Owner: &owner{t: t}}
	if got, err := d.state(t.Context(), 1, nil, "", held, false, none); err != nil || got.Held == nil || *got.Held != held {
		t.Fatal(got.Held)
	}
	if got, err := d.state(t.Context(), 1, nil, "", "", false, none); err != nil || got.Held != nil {
		t.Fatal(*got.Held)
	}
}
