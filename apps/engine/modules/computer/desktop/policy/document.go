package policy

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

// Owner is the one writer of the settings document as the desktop reaches it.
type Owner interface {
	Writes
	Publish(context.Context, service.PublishCommand) (*service.PublishResult, error)
	Withhold(context.Context, service.WithholdCommand) (*service.WithholdResult, error)
	Announce(context.Context, service.AnnounceCommand) (*service.AnnounceResult, error)
	Retract(context.Context, service.RetractCommand) (*service.RetractResult, error)
	Snapshot(context.Context, service.SnapshotQuery) (*service.SnapshotResult, error)
	Watch(context.Context, service.WatchQuery) (*service.WatchResult, error)
	Settled(context.Context, service.SettledQuery) (*service.SettledResult, error)
	StartRestore(context.Context, service.StartRestoreCommand) (*service.StartRestoreResult, error)
	StopRestores(context.Context, service.StopRestoresCommand) (*service.StopRestoresResult, error)
	Quiesce(context.Context, service.QuiesceCommand) (*service.QuiesceResult, error)
}

// Document is the desktop route of the settings document: one method for a
// change, the publication and the states the owner shows. Every answer carries
// the document as it then stands. The stopped document of an original stop is
// written in this process alone.
type Document struct {
	Owner Owner
	// BuildID is the running build, over which a first Finish is judged.
	BuildID string
	// Claim consumes an effect's operation ID before the effect; see Lifetime.
	Claim func(string) error
	// Measured keeps what a recorded host says beside what is saved of it.
	Measured *Measured
	// Changing reports a change under way that writes the settings later than it
	// began; nil where nothing does.
	Changing func() bool
	// Hold takes the authority for a publication the desktop asks for, or answers
	// the code of what refuses it. What the owner publishes with a write of his
	// own is made under the rules of that write.
	Hold func(context.Context) (release func(), refused string)
	// Work begins one record of what the desktop measured or the owner prefers,
	// false while an update holds the authority; nil where nothing refuses it.
	Work func() (leave func(), begun bool)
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
	// codeUpdating refuses a record while an update holds the authority.
	codeUpdating = "AUTHORITY_CHANGE_IN_PROGRESS"
)

// recordable are the changes this route reads from the desktop: what it measured
// and what the owner prefers. Any other kind is refused, a new one too: a change
// of the authority belongs to its owner (Applied), and the records of the key,
// the connector and the edits to theirs. The Agent check records the host under
// its own hold of the authority, so those two kinds have both ways.
var recordable = map[string]bool{
	"general": true, "visitStep": true, "journey": true, "observeChatGpt": true, "capture": true,
	"selectClient": true, "selectApp": true,
	"codexHost": true, "codexHostFailure": true, "codexAgent": true, "codexAgentFailure": true,
}

var recorded = map[service.Status]capability.RecordStatus{
	service.Done: capability.RecordDone, service.Refused: capability.RecordRefused, service.Unknown: capability.RecordUnknown,
}

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// state is one snapshot of the owner on the wire.
func (d Document) state(sequence uint64, shown *document.Object, fault, held string, withheld bool, served peer.Served) wire.SettingsDocumentState {
	state := wire.SettingsDocumentState{Sequence: envelope.Decimal(sequence), Served: served.Kind, Unproven: d.Measured.unproven(shown)}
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
		return state
	}
	state.Error = &fault
	return state
}

// answer is one outcome on the wire. An outcome without a document names why
// the settings cannot be shown.
func (d Document) answer(outcome service.Outcome) (*envelope.Outcome, error) {
	body := wire.SettingsDocumentAnswer{Status: statuses[outcome.Status], State: d.state(outcome.Sequence, outcome.Document, outcome.Error, outcome.Held, outcome.Withheld, outcome.Served)}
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
	return d.state(shown.Sequence, shown.Document, shown.Error, shown.Held, shown.Withheld, shown.Served), nil
}

// refused answers what never reached the owner: an input no change could be read
// from, or a publication that may not be made now.
func (d Document) refused(ctx context.Context, code string) (*envelope.Outcome, error) {
	shown, err := d.Owner.Snapshot(ctx, service.SnapshotQuery{})
	if err != nil {
		return nil, err
	}
	return d.answer(service.Outcome{Status: service.Refused, Code: code, Document: shown.Document, Sequence: shown.Sequence,
		Error: shown.Error, Held: shown.Held, Withheld: shown.Withheld, Served: shown.Served})
}

// effected admits one effect's body under its operation identity.
func effected(request envelope.Request, shape string, into any) bool {
	return request.OperationID != "" && envelope.DecodeBody(request, shape, into) == nil
}

// written makes one change and keeps what it says was proven of the host only if
// the record was written. Both happen inside the owner's turn: no other change's
// publication carries it, and none takes back another's.
func (d Document) written(ctx context.Context, asked Asked, run Run) (service.Outcome, error) {
	return run(ctx, proving{d.Owner, func() func() { return d.Measured.read(asked) }})
}

// proving has a change take what it states of the host with it.
type proving struct {
	Writes
	read func() (undo func())
}

func (p proving) Change(ctx context.Context, command service.ChangeCommand) (*service.ChangeResult, error) {
	command.Beside = p.read
	return p.Writes.Change(ctx, command)
}

// Applied reads one change of the settings for the owner of the authority, which
// makes it once it is admitted. It reads only what a command of the authority
// applies. Its error is an input that is no change: nothing was asked of the
// owner.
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
	if err != nil || !admission.Applied(asked.Kind) {
		return nil, errInput
	}
	return func(ctx context.Context) (capability.Recorded, error) {
		outcome, err := d.written(ctx, asked, run)
		if err != nil {
			return capability.Recorded{}, err
		}
		return capability.Recorded{Status: recorded[outcome.Status], Code: outcome.Code, Document: outcome.Document,
			SourceChanged: outcome.SourceChanged}, nil
	}, nil
}

// Announced tells the owner of the settings of a change that Applied reads, for
// the owner of the authority: before anything is stopped for it, and where it is
// then not made. An input that is no change announces nothing.
func (d Document) Announced(body wire.SettingsDocumentChange) func(context.Context) (unmade func(refused bool) (code string)) {
	return func(ctx context.Context) func(bool) string {
		change, err := Decided(Asked{Kind: body.Kind, Now: body.Now, Input: []byte(body.Input)})
		if err != nil {
			return func(bool) string { return "" }
		}
		// What cannot be marked is said by the change, or by what takes it back.
		_, _ = d.Owner.Announce(ctx, service.AnnounceCommand{Change: change})
		return func(refused bool) string {
			result, err := d.Owner.Retract(ctx, service.RetractCommand{Unknown: !refused})
			if err != nil {
				return ""
			}
			return result.Code
		}
	}
}

// Unchanged reports a change that would leave the settings as they are shown, for
// the owner of the authority: there is nothing to stop anything for. Where the
// file may hold another document than the shown one, nobody can say so.
func (d Document) Unchanged(ctx context.Context, body wire.SettingsDocumentChange) bool {
	change, err := Decided(Asked{Kind: body.Kind, Now: body.Now, Input: []byte(body.Input)})
	if err != nil || body.Revision != nil {
		return false
	}
	shown, err := d.Owner.Snapshot(ctx, service.SnapshotQuery{})
	if err != nil || shown.Document == nil || shown.Unread {
		return false
	}
	next, err := change(shown.Document)
	return err == nil && next == shown.Document
}

func (d Document) change(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.SettingsDocumentChange
	if !effected(request, "SettingsDocumentChange", &body) {
		return envelope.InvalidRequest()
	}
	asked := Asked{Kind: body.Kind, Now: body.Now, Input: []byte(body.Input), BuildID: d.BuildID}
	if body.Revision != nil {
		revision, err := strconv.ParseUint(*body.Revision, 10, 64)
		if err != nil {
			return envelope.InvalidRequest()
		}
		asked.Revision = &revision
	}
	run, err := Command(asked)
	if err != nil || !recordable[asked.Kind] {
		return d.refused(ctx, codeInput)
	}
	if d.Work != nil {
		leave, begun := d.Work()
		if !begun {
			return d.refused(ctx, codeUpdating)
		}
		defer leave()
	}
	outcome, err := d.written(ctx, asked, run)
	if err != nil {
		return nil, err
	}
	return d.answer(outcome)
}

// leftOpen is what the engine before this one left open. A change that cannot be
// read counts as one that nobody can name.
func leftOpen(body wire.SettingsDocumentPublish) service.WithholdCommand {
	left := service.WithholdCommand{Unknown: body.Withheld != nil && *body.Withheld}
	if body.Unanswered == nil {
		return left
	}
	for _, open := range *body.Unanswered {
		change, err := Decided(Asked{Kind: open.Kind, Now: open.Now, Input: []byte(open.Input)})
		if err != nil || !admission.Applied(open.Kind) {
			left.Unknown = true
			continue
		}
		left.Changes = append(left.Changes, change)
	}
	return left
}

// publish serves the approval anew. With the measurement of a check the desktop
// made by itself it only takes that, and serves where publications carry it:
// nothing is written to the settings.
func (d Document) publish(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
	var body wire.SettingsDocumentPublish
	if !effected(request, "SettingsDocumentPublish", &body) {
		return envelope.InvalidRequest()
	}
	// Before anything that can refuse the publication: a later one is made
	// without it.
	if left := leftOpen(body); left.Unknown || len(left.Changes) > 0 {
		if _, err := d.Owner.Withhold(ctx, left); err != nil {
			return nil, err
		}
	}
	command := service.PublishCommand{}
	if body.Measured != nil {
		asked := Asked{Kind: hostKind, Input: []byte(*body.Measured)}
		command.Takes = func(saved *document.Object) bool { return d.Measured.recheck(saved, asked) }
	} else {
		// Only a publication withdraws what a connector that runs is bound to.
		release, code := d.Hold(ctx)
		if release == nil {
			return d.refused(ctx, code)
		}
		defer release()
	}
	result, err := d.Owner.Publish(ctx, command)
	if err != nil {
		return nil, err
	}
	return d.answer(result.Outcome)
}

// next answers the state after the one the caller has, waiting until its
// deadline for a write the owner makes on its own. Asked for a settled state,
// it answers the one behind every change under way.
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
	if body.Settled != nil && *body.Settled {
		return d.settled(waiting)
	}
	// A window asks for states all the time, so its asking is when an approval
	// that a write left unpublished is published again. The answer does not wait
	// for that: what comes of it is a later state.
	if _, err := d.Owner.StartRestore(ctx, service.StartRestoreCommand{}); err != nil {
		return nil, err
	}
	shown, err := d.Owner.Watch(waiting, service.WatchQuery{After: envelope.Uint(body.After)})
	if err != nil {
		return nil, err
	}
	// A retiring owner is waited for no longer.
	if shown.Quiet {
		return &envelope.Outcome{Status: "unavailable", Code: "settings_document_quiet"}, nil
	}
	return envelope.Result(d.state(shown.Sequence, shown.Document, shown.Error, shown.Held, shown.Withheld, shown.Served), nil)
}

// settled answers the state no change is still to write, or that there is none
// to give by the caller's time. A change of the authority works outside the
// owner's turn, so it is looked for before the read and after it.
func (d Document) settled(ctx context.Context) (*envelope.Outcome, error) {
	changing := func() bool { return d.Changing != nil && d.Changing() }
	unsettled := &envelope.Outcome{Status: "unavailable", Code: "settings_document_unsettled"}
	if changing() {
		return unsettled, nil
	}
	shown, err := d.Owner.Settled(ctx, service.SettledQuery{})
	if err != nil {
		return nil, err
	}
	if !shown.Settled || changing() {
		return unsettled, nil
	}
	return envelope.Result(d.state(shown.Sequence, shown.Document, shown.Error, shown.Held, shown.Withheld, shown.Served), nil)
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
