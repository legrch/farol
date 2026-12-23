package policy

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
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
	d := Document{Owner: o,
		Intent: func(_ context.Context, parent string, plan journal.StopSettingsPlan) error {
			intents = append(intents, parent+" "+plan.EffectID)
			return nil
		}}

	_, answer := call(t, d, "computer.settings.document.change", "op", `{"kind":"rename","now":"","input":"{\"name\":\"A\"}"}`)
	if answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "3" || answer.State.Document == nil ||
		answer.State.Error != nil || answer.State.Served != "none" || o.change == nil {
		t.Fatalf("a change: %+v", answer)
	}
	// An input no change can be read from is refused without asking the owner.
	o.change = nil
	_, answer = call(t, d, "computer.settings.document.change", "op", `{"kind":"rename","now":"","input":"{}"}`)
	if answer.Status != "refused" || *answer.Code != "SETTINGS_INPUT_INVALID" || o.change != nil || *answer.State.Error != "SETTINGS_CORRUPT" {
		t.Fatalf("a bad input: %+v", answer)
	}
	o.outcome = service.Outcome{Status: service.Unknown, Code: "SETTINGS_WRITE_FAILED", Sequence: 4, SourceChanged: true,
		Error: "SETTINGS_CORRUPT", Served: peer.Served{Kind: peer.ServedNone}}
	_, answer = call(t, d, "computer.settings.document.clear", "op", `{"operationId":"op-1"}`)
	if answer.Status != "unknown" || !*answer.SourceChanged || answer.State.Document != nil || *answer.State.Error != "SETTINGS_CORRUPT" {
		t.Fatalf("a lost write: %+v", answer)
	}
	call(t, d, "computer.settings.document.release", "op", `{"operationId":"op-1"}`)
	call(t, d, "computer.settings.document.publish", "op", `{}`)

	o.outcome = service.Outcome{Status: service.Done, Document: document, Sequence: 5,
		Served: peer.Served{Kind: peer.ServedGranted, Publication: &connector.Publication{Fence: "4", StoreRevision: "6",
			SettingsRevision: "5", Generation: "2", ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publication"}}}
	digest := `"0000000000000000000000000000000000000000000000000000000000000000"`
	_, answer = call(t, d, "computer.settings.document.stop", "op",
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
