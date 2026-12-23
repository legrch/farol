package policy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	domain "github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// owner answers as the service would and keeps what was asked.
type owner struct {
	seen
	t       *testing.T
	asked   []string
	outcome service.Outcome
	stop    *service.StopCommand
	quiet   bool
}

func (o *owner) Change(ctx context.Context, c service.ChangeCommand) (*service.ChangeResult, error) {
	_, _ = o.seen.Change(ctx, c)
	return &service.ChangeResult{Outcome: o.outcome}, nil
}

func (o *owner) Clear(_ context.Context, c service.ClearCommand) (*service.ClearResult, error) {
	o.asked = append(o.asked, "clear "+c.OperationID)
	return &service.ClearResult{Outcome: o.outcome}, nil
}

func (o *owner) Release(_ context.Context, c service.ReleaseCommand) (*service.ReleaseResult, error) {
	o.asked = append(o.asked, "release "+c.OperationID)
	return &service.ReleaseResult{Outcome: o.outcome}, nil
}

func (o *owner) Publish(context.Context, service.PublishCommand) (*service.PublishResult, error) {
	o.asked = append(o.asked, "publish")
	return &service.PublishResult{Outcome: o.outcome}, nil
}

func (o *owner) Stop(ctx context.Context, c service.StopCommand) (*service.StopResult, error) {
	o.stop = &c
	if err := c.Admit(ctx, journal.StopSettingsPlan{EffectID: c.Selection.EffectID}); err != nil {
		o.t.Fatal(err)
	}
	return &service.StopResult{Outcome: o.outcome, Receipt: journal.StopSettingsReceipt{EffectID: "effect",
		Revision: "5", DocumentDigest: strings.Repeat("d", 64), ComputerGeneration: "1", ConnectorGeneration: "2",
		ConsentDigest: strings.Repeat("c", 64)}}, nil
}

func (o *owner) Snapshot(context.Context, service.SnapshotQuery) (*service.SnapshotResult, error) {
	return &service.SnapshotResult{Error: "SETTINGS_CORRUPT", Sequence: 9, Served: peer.Served{Kind: peer.ServedNone}}, nil
}

func (o *owner) Quiesce(context.Context, service.QuiesceCommand) (*service.QuiesceResult, error) {
	o.quiet = true
	return &service.QuiesceResult{}, nil
}

func (o *owner) Watch(ctx context.Context, q service.WatchQuery) (*service.WatchResult, error) {
	o.asked = append(o.asked, "watch "+strconv.FormatUint(q.After, 10))
	if _, limited := ctx.Deadline(); !limited {
		o.t.Error("a wait without an end")
	}
	return &service.WatchResult{SnapshotResult: service.SnapshotResult{Document: kept(o.t, ""), Sequence: q.After + 1,
		Served: peer.Served{Kind: peer.ServedNone}}, Quiet: o.quiet}, nil
}

func call(t *testing.T, d Document, method, operation, body string) (*desktop.Outcome, wire.SettingsDocumentAnswer) {
	t.Helper()
	outcome, err := d.Methods()[method].Handle(t.Context(), desktop.Request{OperationID: operation, Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	var answer wire.SettingsDocumentAnswer
	if outcome.Status == "ok" && method != "computer.settings.document.next" {
		if err := desktop.ValidateValue("SettingsDocumentAnswer", json.RawMessage(outcome.Data)); err != nil {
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
	var intents []string
	o.outcome.Served = peer.Served{Kind: peer.ServedNone}
	d := Document{Owner: o, Claim: Lifetime(),
		Intent: func(_ context.Context, parent string, plan journal.StopSettingsPlan) error {
			intents = append(intents, parent+" "+plan.EffectID)
			return nil
		}}

	_, answer := call(t, d, "computer.settings.document.change", "op-change", `{"kind":"rename","now":"","input":"{\"name\":\"A\"}"}`)
	if answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "3" || answer.State.Document == nil ||
		answer.State.Error != nil || answer.State.Served != "none" || o.change == nil {
		t.Fatalf("a change: %+v", answer)
	}
	// The document is its own bytes, not text escaped into the frame.
	sent, err := base64.StdEncoding.Strict().DecodeString(*answer.State.Document)
	if err != nil || string(sent) != string(domain.Compact(document)) {
		t.Fatal("the document on the wire", err)
	}
	// An input no change can be read from is refused without asking the owner.
	o.change = nil
	_, answer = call(t, d, "computer.settings.document.change", "op-input", `{"kind":"rename","now":"","input":"{}"}`)
	if answer.Status != "refused" || *answer.Code != "SETTINGS_INPUT_INVALID" || o.change != nil || *answer.State.Error != "SETTINGS_CORRUPT" {
		t.Fatalf("a bad input: %+v", answer)
	}
	o.outcome = service.Outcome{Status: service.Unknown, Code: "SETTINGS_WRITE_FAILED", Sequence: 4, SourceChanged: true,
		Error: "SETTINGS_CORRUPT", Served: peer.Served{Kind: peer.ServedNone}}
	_, answer = call(t, d, "computer.settings.document.clear", "op-clear", `{"operationId":"op-1"}`)
	if answer.Status != "unknown" || !*answer.SourceChanged || answer.State.Document != nil || *answer.State.Error != "SETTINGS_CORRUPT" {
		t.Fatalf("a lost write: %+v", answer)
	}
	call(t, d, "computer.settings.document.release", "op-release", `{"operationId":"op-1"}`)
	call(t, d, "computer.settings.document.publish", "op-publish", `{}`)

	o.outcome = service.Outcome{Status: service.Done, Document: document, Sequence: 5,
		Served: peer.Served{Kind: peer.ServedGranted, Publication: &connector.Publication{Fence: "4", StoreRevision: "6",
			SettingsRevision: "5", Generation: "2", ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publication"}}}
	digest := `"0000000000000000000000000000000000000000000000000000000000000000"`
	_, answer = call(t, d, "computer.settings.document.stop", "op-stop",
		`{"parentOperationId":"parent","effectId":"effect","expectedRevision":"4","expectedDigest":`+digest+
			`,"computerGeneration":"1","connectorGeneration":"2","consentDigest":`+digest+`,"now":"2026-12-23T10:00:00.000Z"}`)
	if answer.State.Served != "granted" || answer.State.Publication == nil || answer.State.Publication.Fence != "4" ||
		answer.State.Publication.PublishOperationId != "publication" {
		t.Fatalf("served in the answer: %+v", answer.State)
	}
	if answer.Receipt == nil || answer.Receipt.Revision != "5" || o.stop.Selection.ExpectedRevision != 4 ||
		len(intents) != 1 || intents[0] != "parent effect" {
		t.Fatalf("a stop: %+v %+v %v", answer, o.stop, intents)
	}

	deadline := desktop.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli()))
	outcome, _ := call(t, d, "computer.settings.document.next", "", `{"after":"5","deadlineMillis":"`+deadline+`"}`)
	var state wire.SettingsDocumentState
	if err := json.Unmarshal(outcome.Data, &state); err != nil || state.Sequence != "6" {
		t.Fatalf("the next state: %+v %v", state, err)
	}
	want := "clear op-1,release op-1,publish,watch 5"
	if got := strings.Join(o.asked, ","); got != want {
		t.Fatalf("asked %q", got)
	}
	// An effect needs its operation identity, and a read takes none.
	o.quiet = true
	deadline = desktop.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli()))
	if outcome, _ := call(t, d, "computer.settings.document.next", "", `{"after":"6","deadlineMillis":"`+deadline+`"}`); outcome.Code != "settings_document_quiet" {
		t.Fatalf("a quiet owner: %+v", outcome)
	}
	for method, operation := range map[string]string{"computer.settings.document.change": "", "computer.settings.document.next": "op"} {
		if outcome, _ := call(t, d, method, operation, `{}`); outcome.Code != "invalid_ingress_request" {
			t.Errorf("%s was admitted: %+v", method, outcome)
		}
	}
}

// The connector record of the key's owner is no change of this route, however
// well its input reads.
func TestTheKeyOwnersChangesAreNotReadFromTheDesktop(t *testing.T) {
	digest := strings.Repeat("a", 64)
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done}}
	d := Document{Owner: o, Claim: Lifetime()}
	for kind, input := range map[string]string{
		"selectTunnel":       `{"tunnelId":"tunnel_fixture"}`,
		"recordCredential":   `{"credential":"stored"}`,
		"beginCredential":    `{}`,
		"completeCredential": `{"tunnelId":"tunnel_fixture","generation":1,"revision":2}`,
		"releaseCredential":  `{"generation":1,"revision":2}`,
		"recordPending":      `{"runtimeGeneration":"` + digest + `"}`,
		"clearPending":       `{}`,
		"attach": `{"workspaceId":null,"runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest +
			`","challengeSha256":"` + digest + `","receiptSha256":"` + digest + `"}`,
	} {
		if _, err := Command(Asked{Kind: kind, Input: []byte(input)}); err != nil {
			t.Fatal(kind, "is not the input the rule reads:", err)
		}
		body, err := json.Marshal(wire.SettingsDocumentChange{Kind: kind, Input: input})
		if err != nil {
			t.Fatal(err)
		}
		_, answer := call(t, d, "computer.settings.document.change", "op-"+kind, string(body))
		if answer.Status != "refused" || answer.Code == nil || *answer.Code != "SETTINGS_INPUT_INVALID" || o.change != nil {
			t.Errorf("%s reached the owner: %+v", kind, answer)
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
	digest := `"0000000000000000000000000000000000000000000000000000000000000000"`
	bodies := map[string]string{
		"computer.settings.document.change":  `{"kind":"rename","now":"","input":"{\"name\":\"A\"}"}`,
		"computer.settings.document.clear":   `{"operationId":"guarded"}`,
		"computer.settings.document.release": `{"operationId":"guarded"}`,
		"computer.settings.document.publish": `{}`,
		"computer.settings.document.stop": `{"parentOperationId":"parent","effectId":"effect","expectedRevision":"4","expectedDigest":` + digest +
			`,"computerGeneration":"1","connectorGeneration":"2","consentDigest":` + digest + `,"now":"2026-12-23T10:00:00.000Z"}`,
	}
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Sequence: 3, Served: peer.Served{Kind: peer.ServedNone}}}
	d := Document{Owner: o, Claim: Lifetime(), Intent: func(context.Context, string, journal.StopSettingsPlan) error { return nil }}
	methods := d.Methods()
	handle := func(method, operation, request string) *desktop.Outcome {
		out, err := methods[method].Handle(t.Context(), desktop.Request{RequestID: request, OperationID: operation, Body: []byte(bodies[method])})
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
		o.asked, o.change, o.stop = nil, nil, nil
		if out := handle(method, operation, "second"); out.Status != "refused" || out.Code != "settings_document_repeated" ||
			len(o.asked) != 0 || o.change != nil || o.stop != nil {
			t.Fatal("repeated", method, out, o.asked)
		}
	}

	// The second arrives while the first is still at work.
	held := &blocked{entered: make(chan struct{}), release: make(chan struct{})}
	d = Document{Owner: held, Claim: Lifetime()}
	methods = d.Methods()
	first := make(chan *desktop.Outcome)
	go func() { first <- handle("computer.settings.document.publish", "once", "first") }()
	<-held.entered
	second := handle("computer.settings.document.publish", "once", "second")
	close(held.release)
	if out := <-first; out.Status != "ok" || second.Code != "settings_document_repeated" || held.publications.Load() != 1 {
		t.Fatal("concurrent", out, second, held.publications.Load())
	}
}

type stops struct{ recorded []journal.StopSettingsPlan }

func (s *stops) Advance(_ context.Context, parent string, phase journal.StopPhase, _ *journal.StopClosure,
	plan *journal.StopSettingsPlan, _ *journal.StopSettingsReceipt, _ *journal.StopCleanupReceipt) (journal.StopEntry, error) {
	if parent != "parent" || phase != journal.StoppedSettingsIntent {
		return journal.StopEntry{}, errors.New("another record")
	}
	s.recorded = append(s.recorded, *plan)
	return journal.StopEntry{}, nil
}

func TestIntendedAndRetire(t *testing.T) {
	record := &stops{}
	if err := Intended(record)(t.Context(), "parent", journal.StopSettingsPlan{}); err != nil || len(record.recorded) != 1 {
		t.Fatal(record.recorded, err)
	}
	if err := Intended(record)(t.Context(), "other", journal.StopSettingsPlan{}); err == nil {
		t.Fatal("an unrecorded intent answered as recorded")
	}
	o := &owner{t: t}
	if err := (&Document{Owner: o}).Retire(); err != nil || !o.quiet {
		t.Fatal(err)
	}
}

// The owner of the authority makes a change of this route itself, once.
func TestAnAppliedChangeAnswersAsItsOwnerDid(t *testing.T) {
	revision := "7"
	o := &owner{t: t, outcome: service.Outcome{Status: service.Unknown, Code: "SETTINGS_WRITE_FAILED", SourceChanged: true}}
	d := Document{Owner: o}
	apply, err := d.Applied(wire.SettingsDocumentChange{Kind: "rename", Now: "now", Revision: &revision, Input: `{"name":"Desk"}`})
	if err != nil || o.change != nil {
		t.Fatal("asked before it was admitted", err)
	}
	recorded, err := apply(context.Background())
	if err != nil || recorded.Status != capability.RecordUnknown || recorded.Code != "SETTINGS_WRITE_FAILED" || !recorded.SourceChanged ||
		o.change == nil || *o.change.Revision != 7 {
		t.Fatal(recorded, err)
	}
	odd := "x"
	for _, body := range []wire.SettingsDocumentChange{
		{Kind: "rename", Input: `{"name":""}`}, {Kind: "none", Input: `{}`}, {Kind: "rename", Revision: &odd, Input: `{"name":"a"}`},
		{Kind: "recordCredential", Input: `{"credential":"stored"}`},
	} {
		if apply, err := d.Applied(body); err == nil || apply != nil {
			t.Fatal(body.Kind, "is read as a change")
		}
	}
}
