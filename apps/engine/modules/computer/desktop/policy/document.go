package policy

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

// Owner is the one writer of the settings document as the desktop reaches it.
type Owner interface {
	Record(context.Context, service.RecordCommand) (*service.RecordResult, error)
	Publish(context.Context, service.PublishCommand) (*service.PublishResult, error)
	Snapshot(context.Context, service.SnapshotQuery) (*service.SnapshotResult, error)
	Next(context.Context, service.NextQuery) (*service.NextResult, error)
	Unproven(context.Context, service.UnprovenQuery) (*service.UnprovenResult, error)
	StopRestores(context.Context, service.StopRestoresCommand) (*service.StopRestoresResult, error)
	Quiesce(context.Context, service.QuiesceCommand) (*service.QuiesceResult, error)
}

// Document is the desktop route of the settings document: one method for a
// change, the publication and the states the owner shows. Every answer carries
// the document as it then stands. The stopped document of an original stop is
// written in this process alone.
type Document struct {
	Owner Owner
	// Claim consumes an effect's operation ID before the effect; see Lifetime.
	Claim func(string) error
}

// Lifetime is the claim set of one backend lifetime: an operation ID is
// admitted once and never forgotten. It is apart from the root's claim set,
// which refuses everything once the root is closed, while the settings are
// still written then.
func Lifetime() func(string) error {
	var mu sync.Mutex
	claimed := fence.New()
	return func(operation string) error {
		mu.Lock()
		defer mu.Unlock()
		return claimed.Claim(operation)
	}
}

// codeRepeated answers an operation ID already consumed. It is no answer about what
// that operation did: the desktop reads it as unknown.
const codeRepeated = "settings_document_repeated"

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// state is one snapshot of the owner on the wire.
func (d Document) state(ctx context.Context, sequence uint64, shown *document.Object, fault, held string, withheld bool, served peer.Served) (wire.SettingsDocumentState, error) {
	state := wire.SettingsDocumentState{Sequence: envelope.Decimal(sequence), Served: served.Kind}
	unproven, err := d.Owner.Unproven(ctx, service.UnprovenQuery{Document: shown})
	if err != nil {
		return state, err
	}
	if codex := unproven.Codex; codex != nil {
		state.Unproven = &wire.SettingsDocumentUnproven{ExecutablePath: codex.ExecutablePath, ExecutableSha256: codex.ExecutableSHA256}
	}
	if held != "" {
		state.Held = &held
	}
	if withheld {
		state.Withheld = &withheld
	}
	if p := served.Publication; p != nil {
		state.Publication = &wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision,
			SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID}
	}
	// The document travels as its own bytes: its numbers and depth are judged by
	// the desktop's schema, not by the wire, and base64 keeps a document of the
	// file's size inside a frame whatever it holds, which text escaped a second
	// time does not.
	if shown != nil {
		encoded := base64.StdEncoding.EncodeToString(document.Compact(shown))
		state.Document = &encoded
		return state, nil
	}
	state.Error = &fault
	return state, nil
}

// answer is one outcome on the wire. An outcome without a document names why
// the settings cannot be shown.
func (d Document) answer(ctx context.Context, outcome service.Outcome) (*envelope.Outcome, error) {
	state, err := d.state(ctx, outcome.Sequence, outcome.Document, outcome.Error, outcome.Held, outcome.Withheld, outcome.Served)
	if err != nil {
		return nil, err
	}
	body := wire.SettingsDocumentAnswer{Status: statuses[outcome.Status], State: state}
	if outcome.Code != "" {
		body.Code = &outcome.Code
	}
	if outcome.SourceChanged {
		body.SourceChanged = &outcome.SourceChanged
	}
	return envelope.Result(body, nil)
}

// Shown is the settings as the owner now shows them, for the answer of another
// owner's method that changed them.
func (d Document) Shown(ctx context.Context) (wire.SettingsDocumentState, error) {
	shown, err := d.Owner.Snapshot(ctx, service.SnapshotQuery{})
	if err != nil {
		return wire.SettingsDocumentState{}, err
	}
	return d.state(ctx, shown.Sequence, shown.Document, shown.Error, shown.Held, shown.Withheld, shown.Served)
}

// effected admits one effect's body under its operation identity.
func effected(request envelope.Request, shape string, into any) bool {
	return request.OperationID != "" && envelope.DecodeBody(request, shape, into) == nil
}

func (d Document) change(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.SettingsDocumentChange
	if !effected(request, "SettingsDocumentChange", &body) {
		return envelope.InvalidRequest()
	}
	asked := service.Asked{Kind: body.Kind, Now: body.Now, Input: []byte(body.Input)}
	if body.Revision != nil {
		revision, err := strconv.ParseUint(*body.Revision, 10, 64)
		if err != nil {
			return envelope.InvalidRequest()
		}
		asked.Revision = &revision
	}
	result, err := d.Owner.Record(ctx, service.RecordCommand{Asked: asked})
	if err != nil {
		return nil, err
	}
	return d.answer(ctx, result.Outcome)
}

func (d Document) publish(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.SettingsDocumentPublish
	if !effected(request, "SettingsDocumentPublish", &body) {
		return envelope.InvalidRequest()
	}
	command := service.PublishCommand{Withheld: body.Withheld != nil && *body.Withheld}
	if body.Unanswered != nil {
		for _, open := range *body.Unanswered {
			command.Unanswered = append(command.Unanswered, service.Asked{Kind: open.Kind, Now: open.Now, Input: []byte(open.Input)})
		}
	}
	if body.Measured != nil {
		command.Measured = []byte(*body.Measured)
	}
	result, err := d.Owner.Publish(ctx, command)
	if err != nil {
		return nil, err
	}
	return d.answer(ctx, result.Outcome)
}

func (d Document) next(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.SettingsDocumentNext
	if !envelope.DecodeRead(request, "SettingsDocumentNext", &body) {
		return envelope.InvalidRequest()
	}
	until, err := exchange.Deadline(envelope.Uint(body.DeadlineMillis))
	if err != nil {
		return envelope.InvalidRequest()
	}
	waiting, done := context.WithDeadline(ctx, until)
	defer done()
	shown, err := d.Owner.Next(waiting, service.NextQuery{After: envelope.Uint(body.After), Settled: body.Settled != nil && *body.Settled})
	if err != nil {
		return nil, err
	}
	if shown.Quiet {
		return &envelope.Outcome{Status: "unavailable", Code: "settings_document_quiet"}, nil
	}
	if shown.Unsettled {
		return &envelope.Outcome{Status: "unavailable", Code: "settings_document_unsettled"}, nil
	}
	state, err := d.state(ctx, shown.Sequence, shown.Document, shown.Error, shown.Held, shown.Withheld, shown.Served)
	return envelope.Result(state, err)
}

// StopRestores ends what the writer publishes by itself, before the
// publication is closed: a Restore that met it closed would lose the writer.
func (d *Document) StopRestores() error {
	_, err := d.Owner.StopRestores(context.Background(), service.StopRestoresCommand{})
	return err
}

// Retire ends the restoring and the waiting of the desktop for the next state,
// for a runtime that retires or closes.
func (d *Document) Retire() error {
	if err := d.StopRestores(); err != nil {
		return err
	}
	_, err := d.Owner.Quiesce(context.Background(), service.QuiesceCommand{})
	return err
}

// Methods are the document's methods. A change waits for the owner's turn, so
// none of them holds the ordinary lane.
func (d Document) Methods() map[string]envelope.Method {
	method := func(handle func(context.Context, envelope.Request) (*envelope.Outcome, error)) envelope.Method {
		return envelope.Method{Concurrent: true, Handle: handle}
	}
	// An effect without an operation ID is refused by its handler.
	effect := func(handle func(context.Context, envelope.Request) (*envelope.Outcome, error)) envelope.Method {
		return method(func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			if request.OperationID != "" {
				switch err := d.Claim(request.OperationID); {
				case errors.Is(err, fence.ErrReused):
					return &envelope.Outcome{Status: "refused", Code: codeRepeated}, nil
				case err != nil:
					return envelope.InvalidRequest()
				}
			}
			return handle(ctx, request)
		})
	}
	next := method(d.next)
	next.Lane = envelope.Lane{Name: "settings", Body: "SettingsDocumentNext"}
	return map[string]envelope.Method{
		"computer.settings.document.change":  effect(d.change),
		"computer.settings.document.publish": effect(d.publish),
		"computer.settings.document.next":    next,
	}
}
