package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The owners around one change of the Computer's authority, as its owner uses
// them. Every one is in process: no step of a stop asks the desktop anything
// but what Admissions already holds.

// AuthorityRecords is the settings document's owner as a change uses it.
type AuthorityRecords interface {
	// Current is the document, nil where the settings cannot be shown. It waits
	// for no turn.
	Current(context.Context) *document.Object
	// Stop writes the stopped document of an original stop in one turn of that
	// owner. The receipt is that of a RecordDone alone.
	Stop(context.Context, StoppedPublication) (connector.Recorded, journal.StopSettingsReceipt)
	// Missed tells that owner of a command of the computer's owner that is
	// refused before its change reaches the settings.
	Missed(context.Context)
}

// AuthorityChanges is the settings document's owner as the changes that an admitted
// command makes of it.
type AuthorityChanges interface {
	// Applied reads one change, which apply makes once the command is admitted. It
	// reads only what a command of the authority applies; its error is an input
	// that is no change, and then nothing was asked for.
	Applied(authority.Change) (apply func(context.Context) (connector.Recorded, error), err error)
	// Announced tells that owner of a change that Applied reads: before anything
	// is stopped for it, and by unmade where it is then not made. An input that is
	// no change announces nothing.
	Announced(authority.Change) func(context.Context) (unmade func(refused bool) (code string))
	// SaveRoute saves the Task route over the revision its owner approved, and
	// ForgetRoute forgets it, also where there is none.
	SaveRoute(ctx context.Context, route *document.Object, revision uint64, now string) (connector.Recorded, error)
	ForgetRoute(context.Context) (connector.Recorded, error)
	// AnnouncedRoute is Announced for a route, and for its removal where it is nil.
	AnnouncedRoute(route *document.Object) func(context.Context) (unmade func(refused bool) (code string))
	// ByOwner marks what is announced and made under it as the owner's own write.
	ByOwner(context.Context) context.Context
}

// AuthorityCodex is the settings document's owner as a command has a Codex checked
// and its result saved.
type AuthorityCodex interface {
	// Check runs the program, bounded, and waits for no change under way. Nothing is
	// saved or told by it. An error says that ctx ended, and the program with it.
	Check(context.Context, settings.CodexChoice) (CodexChecked, error)
}

// CodexChecked is what a check found, and the one change it asks for.
type CodexChecked struct {
	// Refused is why nothing ran: no Codex is saved, or the settings cannot be read.
	Refused string
	// Found is what was proven. Without it Failed says why nothing was.
	Found  *settings.Checked
	Failed settings.CodexCode
	// Report tells the log which schema proof refused, where one did.
	Report func(context.Context)
	// Apply and Announce are those of an admitted change. They are nil where there is
	// nothing to save.
	Apply    func(context.Context) (connector.Recorded, error)
	Announce func(context.Context) (unmade func(refused bool) (code string))
	// Unchanged reports a failure that says nothing about the settings as they are
	// shown. It is nil for a Codex that was found.
	Unchanged func(context.Context) bool
}

// AuthorityFolders is the folders' owner as an admitted command has a folder
// approved or verified.
type AuthorityFolders interface {
	Add(context.Context, folder.Facts, authority.Addition) (AuthorityAdded, error)
	Verify(context.Context, folder.Facts, authority.Verification) (connector.AuthorityVerified, error)
	// Identify says which directory stands at an approved path, as
	// ResumeFolders.Identify does.
	Identify(ctx context.Context, root string) (identity authority.RootIdentity, unread bool, err error)
}

// AuthorityAdded names the approved folder.
type AuthorityAdded struct {
	connector.Recorded
	WorkspaceID string
	Revision    uint64
}

// StoppedPublication is what the stopped document is written over.
type StoppedPublication struct {
	Selection settings.Selection
	At        time.Time
	// Admit records the intent before any save.
	Admit func(context.Context, journal.StopSettingsPlan) error
	// Current says the stop may still write. It is asked inside the turn.
	Current func() bool
}

// OriginalStops is the owner of the durable record of original stops.
type OriginalStops interface {
	Status(context.Context) (journal.StopLedger, error)
	Begin(context.Context, journal.StopRequest) (journal.StopEntry, bool, error)
	Advance(
		ctx context.Context, parentID string, phase journal.StopPhase,
		closure *journal.StopClosure, plan *journal.StopSettingsPlan,
		saved *journal.StopSettingsReceipt, cleanup *journal.StopCleanupReceipt,
	) (journal.StopEntry, error)
}

// ConfirmedStop names a stop the lifecycle confirmed in this lifetime.
type ConfirmedStop struct{ LifecycleID, StopRevision, PreparationRevision string }

// ExecutionLifecycle is the owner of the processes that execute Computer
// calls, as a change of the authority asks about it: the owner of the
// connector's stops begins and confirms them. Its revisions are those of
// StartLifecycle: nothing is remembered of a Stop for its asker.
type ExecutionLifecycle interface {
	// HasUnconfirmedStop reports a stop that was asked for and never confirmed.
	HasUnconfirmedStop(context.Context) (bool, error)
	// ConfirmedStop is the confirmation of the Stop of that revision; false
	// where there is none, or it is not the newest any more.
	ConfirmedStop(ctx context.Context, seen connector.StartRevision) (ConfirmedStop, bool)
}

// Closure is the original acknowledgement of one close of the connector.
type Closure struct {
	// Closed is false where the close answered that it did not close; the rest
	// then says nothing of a stopped connector.
	Closed                                            bool
	OperationID, Digest, BackendGeneration, RuntimeID string
}

// OriginalHalt is one stop of the connector under an original stop. Admit
// records that stop; it is asked under the turn of the halt, so that no other
// stop runs between the record and the close, and false asks nothing more.
type OriginalHalt struct {
	Parent string
	Admit  func(context.Context) bool
}

// Halted is what a confirmed halt left: the close and the revision of its Stop.
type Halted struct {
	Closure  Closure
	Revision connector.StartRevision
}

// AuthorityStarts is the owner of the connector's starts and stops as a change
// of the authority asks about the connector and stops it.
type AuthorityStarts interface {
	// State answers from memory, without a lock that a stop or a start holds: a
	// drain asks it inside the settings turn.
	State() connector.Process
	// Halt stops the connector under the original stop, as the one owner of its
	// stops does: the lifecycle, the tunnel, what is served and the connector. An
	// error is a stop that is not confirmed. A close that left no receipt answers
	// the zero Closure. Asked with neither Parent nor Admit it is the ordinary
	// Stop's halt, which records no original stop.
	Halt(context.Context, OriginalHalt) (Halted, error)
	// StopIdle begins and confirms the lifecycle's Stop of a connector that does
	// not run, under the turn of its stops. asked is false where an original stop
	// restricts or a tunnel runs: nothing was asked. An error is a Stop that is
	// not confirmed.
	StopIdle(context.Context) (asked bool, err error)
}

// AuthoritySession is the open connector session as a change of the authority
// asks about it.
type AuthoritySession interface {
	// Binding is the running connector's; false where none runs.
	Binding() (wire.Binding, bool)
}

// AuthoritySlot is the connector's one slot as a change of the authority uses
// it: its checks, and the change itself.
type AuthoritySlot interface {
	CheckSlot
	// Busy reports a task that holds the slot.
	Busy() bool
	// Claim takes the slot, so that no start, check or verification runs; false
	// where another task holds it.
	Claim() (release func(), ok bool)
	// EndChecks ends the hold of every check that lasts between its calls.
	EndChecks()
}

// Holder is what holds the reservation: a change of the authority or a
// connector start. When two interleave exactly one proceeds, so that neither
// starts carrying the authority the other is about to replace.
type Holder string

const (
	HolderChange Holder = "authority-change"
	HolderStart  Holder = "connector-start"
)

// Held names who holds the reservation that was asked for and, for a change,
// its command.
type Held struct {
	HeldBy  Holder
	Running admission.Command
}

// AuthorityReservation is the one reservation as the change of the authority
// takes it.
type AuthorityReservation interface {
	// Take takes it without waiting. A nil release is a refusal, and held says
	// who has it.
	Take(Holder, admission.Command) (release func(), held Held)
	// Changing reports that somebody holds it now.
	Changing() bool
}

// KeyReservation is the owner of a change of the authority as a connector key
// change asks it. A key change crosses the settings and the private file: it
// excludes a connector start and every authority change, and stops nothing.
type KeyReservation interface {
	// ReserveKeyChange answers without waiting. A nil release is a refusal and
	// Recorded says which; otherwise release ends the reservation.
	ReserveKeyChange(context.Context) (release func(), refused connector.Recorded)
}

// ChangeReservation is the owner of a change of the authority as a change asks
// it that its own owner makes: nothing is stopped for it.
type ChangeReservation interface {
	// HoldChange answers without waiting; false where another holds it.
	HoldChange(context.Context) (release func(), held bool)
}

// Admissions is what the desktop's own admissions say, as this process holds
// it, and the desktop as a command of the computer's owner asks it. The facts
// are pushed by computer.desktop.facts, served in the order it was sent. A
// change runs as long as a stop takes, so the transport serves change, hold and
// release as Concurrent methods: none waits behind another, and none holds a
// push back.
type Admissions interface {
	// Facts answers from memory, without a lock of another owner: a drain asks
	// it inside the settings turn. A Quit is set in it before Quit goes on.
	Facts() host.Facts
}
