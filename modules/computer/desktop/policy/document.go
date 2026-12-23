package policy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/domain/settings"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the one writer of the settings document as the desktop reaches it.
type Owner interface {
	Writes
	Clear(context.Context, service.ClearCommand) (*service.ClearResult, error)
	Release(context.Context, service.ReleaseCommand) (*service.ReleaseResult, error)
	Publish(context.Context, service.PublishCommand) (*service.PublishResult, error)
	Stop(context.Context, service.StopCommand) (*service.StopResult, error)
	Snapshot(context.Context, service.SnapshotQuery) (*service.SnapshotResult, error)
	Watch(context.Context, service.WatchQuery) (*service.WatchResult, error)
	Quiesce(context.Context, service.QuiesceCommand) (*service.QuiesceResult, error)
}

// Document is the desktop route of the settings document: one method for a
// change, the hold and record of a guarded edit, the publication, the stopped
// document and the states the owner shows. Every answer carries the document
// as it then stands.
type Document struct {
	Owner Owner
	// Intent records a stop's settings intent in its journal before any save.
	Intent func(context.Context, string, journal.StopSettingsPlan) error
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

const (
	codeInput = "SETTINGS_INPUT_INVALID"
	// codeRepeated answers an operation ID already consumed. It is no answer
	// about what that operation did: the desktop reads it as unknown.
	codeRepeated = "settings_document_repeated"
)

// custodied are the changes of the connector record that the owner of the key and
// the app check makes alone, under its own order of effects: this route reads
// none of them from the desktop.
var custodied = map[string]bool{
	"selectTunnel": true, "recordCredential": true, "beginCredential": true, "completeCredential": true,
	"releaseCredential": true, "recordPending": true, "clearPending": true, "attach": true,
}

var recorded = map[service.Status]capability.RecordStatus{
	service.Done: capability.RecordDone, service.Refused: capability.RecordRefused, service.Unknown: capability.RecordUnknown,
}

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// state is one snapshot of the owner on the wire.
func state(sequence uint64, shown *document.Object, fault string, served peer.Served) wire.SettingsDocumentState {
	state := wire.SettingsDocumentState{Sequence: desktop.Decimal(sequence), Served: served.Kind}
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
		return state
	}
	state.Error = &fault
	return state
}

// answer is one outcome on the wire. An outcome without a document names why
// the settings cannot be shown.
func answer(outcome service.Outcome, receipt *journal.StopSettingsReceipt) (*desktop.Outcome, error) {
	body := wire.SettingsDocumentAnswer{Status: statuses[outcome.Status], State: state(outcome.Sequence, outcome.Document, outcome.Error, outcome.Served)}
	if outcome.Code != "" {
		body.Code = &outcome.Code
	}
	if outcome.SourceChanged {
		body.SourceChanged = &outcome.SourceChanged
	}
	if receipt != nil {
		body.Receipt = &wire.ComputerStopSettingsAck{EffectId: receipt.EffectID, Revision: receipt.Revision,
			DocumentDigest: receipt.DocumentDigest, ComputerGeneration: receipt.ComputerGeneration,
			ConnectorGeneration: receipt.ConnectorGeneration, ConsentDigest: receipt.ConsentDigest}
	}
	return desktop.Result(body, nil)
}

// Shown is the settings as the owner now shows them, for the answer of another
// owner's method that changed them.
func (d Document) Shown(ctx context.Context) (wire.SettingsDocumentState, error) {
	shown, err := d.Owner.Snapshot(ctx, service.SnapshotQuery{})
	if err != nil {
		return wire.SettingsDocumentState{}, err
	}
	return state(shown.Sequence, shown.Document, shown.Error, shown.Served), nil
}

// refused answers an input no change could be read from.
func (d Document) refused(ctx context.Context) (*desktop.Outcome, error) {
	shown, err := d.Owner.Snapshot(ctx, service.SnapshotQuery{})
	if err != nil {
		return nil, err
	}
	return answer(service.Outcome{Status: service.Refused, Code: codeInput, Document: shown.Document, Sequence: shown.Sequence,
		Error: shown.Error, Served: shown.Served}, nil)
}

// effected admits one effect's body under its operation identity.
func effected(request desktop.Request, shape string, into any) bool {
	return request.OperationID != "" && desktop.DecodeBody(request, shape, into) == nil
}

// Applied reads one change of the settings for the owner of the authority, which
// makes it once it is admitted. Its error is an input that is no change: nothing
// was asked of the owner.
func (d Document) Applied(body wire.SettingsDocumentChange) (func(context.Context) (capability.Recorded, error), error) {
	asked := Asked{Kind: body.Kind, Now: body.Now, Input: []byte(body.Input)}
	if body.Revision != nil {
		revision, err := strconv.ParseUint(*body.Revision, 10, 64)
		if err != nil {
			return nil, errInput
		}
		asked.Revision = &revision
	}
	run, err := Command(asked)
	if err != nil || custodied[asked.Kind] {
		return nil, errInput
	}
	return func(ctx context.Context) (capability.Recorded, error) {
		outcome, err := run(ctx, d.Owner)
		if err != nil {
			return capability.Recorded{}, err
		}
		return capability.Recorded{Status: recorded[outcome.Status], Code: outcome.Code, Document: outcome.Document,
			SourceChanged: outcome.SourceChanged}, nil
	}, nil
}

func (d Document) change(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.SettingsDocumentChange
	if !effected(request, "SettingsDocumentChange", &body) {
		return desktop.InvalidRequest()
	}
	asked := Asked{Kind: body.Kind, Now: body.Now, Input: []byte(body.Input)}
	if body.Revision != nil {
		revision, err := strconv.ParseUint(*body.Revision, 10, 64)
		if err != nil {
			return desktop.InvalidRequest()
		}
		asked.Revision = &revision
	}
	run, err := Command(asked)
	if err != nil || custodied[asked.Kind] {
		return d.refused(ctx)
	}
	outcome, err := run(ctx, d.Owner)
	if err != nil {
		return nil, err
	}
	return answer(outcome, nil)
}

func (d Document) clear(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.SettingsDocumentOperation
	if !effected(request, "SettingsDocumentOperation", &body) {
		return desktop.InvalidRequest()
	}
	result, err := d.Owner.Clear(ctx, service.ClearCommand{OperationID: body.OperationId})
	if err != nil {
		return nil, err
	}
	return answer(result.Outcome, nil)
}

func (d Document) release(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.SettingsDocumentOperation
	if !effected(request, "SettingsDocumentOperation", &body) {
		return desktop.InvalidRequest()
	}
	result, err := d.Owner.Release(ctx, service.ReleaseCommand{OperationID: body.OperationId})
	if err != nil {
		return nil, err
	}
	return answer(result.Outcome, nil)
}

func (d Document) publish(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.Empty
	if !effected(request, "Empty", &body) {
		return desktop.InvalidRequest()
	}
	result, err := d.Owner.Publish(ctx, service.PublishCommand{})
	if err != nil {
		return nil, err
	}
	return answer(result.Outcome, nil)
}

// stop publishes the stopped document of the original durable stop, recording
// its intent in the journal before any save.
func (d Document) stop(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.SettingsDocumentStop
	if !effected(request, "SettingsDocumentStop", &body) {
		return desktop.InvalidRequest()
	}
	selection := settings.Selection{EffectID: body.EffectId, ExpectedRevision: desktop.Uint(body.ExpectedRevision),
		ExpectedDigest: body.ExpectedDigest, ComputerGeneration: desktop.Uint(body.ComputerGeneration),
		ConnectorGeneration: desktop.Uint(body.ConnectorGeneration), ConsentDigest: body.ConsentDigest}
	input, err := json.Marshal(map[string]any{"purpose": "stop", "revision": selection.ExpectedRevision})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(change{Kind: "publishStop", Now: body.Now, Input: input})
	if err != nil {
		return nil, err
	}
	rule, err := Change(raw)
	if err != nil {
		return nil, err
	}
	var intent func(context.Context, journal.StopSettingsPlan) error
	if d.Intent != nil {
		intent = func(ctx context.Context, plan journal.StopSettingsPlan) error {
			return d.Intent(ctx, body.ParentOperationId, plan)
		}
	}
	// The desktop holds its admission for the whole call.
	result, err := d.Owner.Stop(ctx, service.StopCommand{Selection: selection, Rule: rule, Admit: intent,
		Current: func() bool { return true }})
	if err != nil {
		return nil, err
	}
	var receipt *journal.StopSettingsReceipt
	if result.Status == service.Done {
		receipt = &result.Receipt
	}
	return answer(result.Outcome, receipt)
}

// next answers the state after the one the caller has, waiting until its
// deadline for a write the owner makes on its own.
func (d Document) next(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
	var body wire.SettingsDocumentNext
	if !desktop.DecodeRead(request, "SettingsDocumentNext", &body) {
		return desktop.InvalidRequest()
	}
	until, err := exchange.Deadline(desktop.Uint(body.DeadlineMillis))
	if err != nil {
		return desktop.InvalidRequest()
	}
	waiting, done := context.WithDeadline(ctx, until)
	defer done()
	shown, err := d.Owner.Watch(waiting, service.WatchQuery{After: desktop.Uint(body.After)})
	if err != nil {
		return nil, err
	}
	// A retiring owner is waited for no longer.
	if shown.Quiet {
		return &desktop.Outcome{Status: "unavailable", Code: "settings_document_quiet"}, nil
	}
	return desktop.Result(state(shown.Sequence, shown.Document, shown.Error, shown.Served), nil)
}

// Retire ends the waiting of the desktop for the next state, for a runtime
// that retires or closes.
func (d *Document) Retire() error {
	_, err := d.Owner.Quiesce(context.Background(), service.QuiesceCommand{})
	return err
}

// Journal is the durable record of an original stop.
type Journal interface {
	Advance(context.Context, string, journal.StopPhase, *journal.StopClosure, *journal.StopSettingsPlan,
		*journal.StopSettingsReceipt, *journal.StopCleanupReceipt) (journal.StopEntry, error)
}

// Intended records a stop's settings intent in that journal.
func Intended(stops Journal) func(context.Context, string, journal.StopSettingsPlan) error {
	return func(ctx context.Context, parent string, plan journal.StopSettingsPlan) error {
		_, err := stops.Advance(ctx, parent, journal.StoppedSettingsIntent, nil, &plan, nil, nil)
		return err
	}
}

// Methods are the document's methods. A change waits for the owner's turn, so
// none of them holds the ordinary lane.
func (d Document) Methods() map[string]desktop.Method {
	method := func(handle func(context.Context, desktop.Request) (*desktop.Outcome, error)) desktop.Method {
		return desktop.Method{Concurrent: true, Handle: handle}
	}
	// An effect without an operation ID is refused by its handler.
	effect := func(handle func(context.Context, desktop.Request) (*desktop.Outcome, error)) desktop.Method {
		return method(func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
			if request.OperationID != "" {
				switch err := d.Claim(request.OperationID); {
				case errors.Is(err, fence.ErrReused):
					return &desktop.Outcome{Status: "refused", Code: codeRepeated}, nil
				case err != nil:
					return desktop.InvalidRequest()
				}
			}
			return handle(ctx, request)
		})
	}
	return map[string]desktop.Method{
		"computer.settings.document.change":  effect(d.change),
		"computer.settings.document.clear":   effect(d.clear),
		"computer.settings.document.release": effect(d.release),
		"computer.settings.document.publish": effect(d.publish),
		"computer.settings.document.stop":    effect(d.stop),
		"computer.settings.document.next":    method(d.next),
	}
}
