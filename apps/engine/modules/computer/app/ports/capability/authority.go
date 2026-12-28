package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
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
	Stop(context.Context, StoppedPublication) (Recorded, journal.StopSettingsReceipt)
	// Missed tells that owner of a command of the computer's owner that is
	// refused before its change reaches the settings.
	Missed(context.Context)
}

// AuthorityChange is one change of the settings that a command of the authority
// applies, as it was asked for: its kind, the clock, the revision it was decided
// over where that matters, and its raw input.
type AuthorityChange struct {
	Kind, Now string
	Revision  *uint64
	Input     []byte
}

// AuthorityChanges is the settings document's owner as the changes that an admitted
// command makes of it.
type AuthorityChanges interface {
	// Applied reads one change, which apply makes once the command is admitted. It
	// reads only what a command of the authority applies; its error is an input
	// that is no change, and then nothing was asked for.
	Applied(AuthorityChange) (apply func(context.Context) (Recorded, error), err error)
	// Announced tells that owner of a change that Applied reads: before anything
	// is stopped for it, and by unmade where it is then not made. An input that is
	// no change announces nothing.
	Announced(AuthorityChange) func(context.Context) (unmade func(refused bool) (code string))
	// ByOwner marks what is announced and made under it as the owner's own write.
	ByOwner(context.Context) context.Context
}

// AuthorityCodex is the settings document's owner as a command has a Codex checked
// and its result saved.
type AuthorityCodex interface {
	// Check runs the program, bounded, and waits for no change under way. Nothing is
	// saved or told by it. An error says that ctx ended, and the program with it.
	Check(context.Context, CodexChoice) (CodexChecked, error)
}

// CodexChoice names the Codex to check. Without a Path that is the saved one.
// Expected is the file that a search read there.
type CodexChoice struct {
	Path     string
	Expected *settings.Codex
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
	Apply    func(context.Context) (Recorded, error)
	Announce func(context.Context) (unmade func(refused bool) (code string))
	// Unchanged reports a failure that says nothing about the settings as they are
	// shown. It is nil for a Codex that was found.
	Unchanged func(context.Context) bool
}

// AuthorityFolders is the folders' owner as an admitted command has a folder
// approved or verified.
type AuthorityFolders interface {
	Add(context.Context, AuthorityFacts, AuthorityAddition) (AuthorityAdded, error)
	Verify(context.Context, AuthorityFacts, AuthorityVerification) (AuthorityVerified, error)
	// Identify says which directory stands at an approved path, as
	// ResumeFolders.Identify does.
	Identify(ctx context.Context, root string) (identity authority.RootIdentity, unread bool, err error)
}

// AuthorityFacts is the desktop's admissions as a folder command judges them, and
// whether another holds the connector's slot.
type AuthorityFacts struct{ Connecting, Closed, Editing bool }

// AuthorityAddition approves the pending pick of SelectionID or, without one, what
// the desktop picked just now.
type AuthorityAddition struct {
	SelectionID string
	Picked      *AuthorityPicked
	Access      authority.Access
}

// AuthorityPicked is what the native folder picker answered and what was measured
// then.
type AuthorityPicked struct {
	Answer, Root, Label string
	Identity            authority.RootIdentity
}

// AuthorityAdded names the approved folder.
type AuthorityAdded struct {
	Recorded
	WorkspaceID string
}

// AuthorityVerification is the owner's verification of one folder. A Revision
// narrows it to exactly that document; Confirms makes it Farol's own check, as
// in ResumeVerification.
type AuthorityVerification struct {
	WorkspaceID, CheckID, Runtime string
	Revision                      *uint64
	Confirms                      *authority.RootIdentity
}

// AuthorityVerified is what a verification found beside its answer.
type AuthorityVerified struct {
	Recorded
	WritableByOthers bool
	Drift            folder.Drift
	// Unread: the check did not read its folder in time and judged nothing.
	Unread bool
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

// WorkspaceContinuity says a change of a folder's identity is still recorded.
type WorkspaceContinuity interface {
	Pending(context.Context) (bool, error)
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
	ConfirmedStop(ctx context.Context, seen StartRevision) (ConfirmedStop, bool)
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
	Revision StartRevision
}

// ExecutionConnector is the connector as a change of the authority asks about
// it and stops it.
type ExecutionConnector interface {
	Running() bool
	// Busy reports a task that holds the connector's one slot.
	Busy() bool
	// Starting reports a start in progress. A start holds the slot, so Starting
	// implies Busy.
	Starting() bool
	// Unresolved reports an earlier process effect of unknown outcome. It answers
	// from memory, without a lock: a drain asks it inside the settings turn.
	Unresolved() bool
	// Claim takes the slot, so that no start, check or verification runs; false
	// where another task holds it.
	Claim() (release func(), ok bool)
	// EndChecks ends the hold of every check that lasts between its calls.
	EndChecks()
	// Binding is the running connector's; false where none runs.
	Binding() (connector.Binding, bool)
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

// KeyReservation is the owner of a change of the authority as a connector key
// change asks it. A key change crosses the settings and the private file: it
// excludes a connector start and every authority change, and stops nothing.
type KeyReservation interface {
	// ReserveKeyChange answers without waiting. A nil release is a refusal and
	// Recorded says which; otherwise release ends the reservation.
	ReserveKeyChange(context.Context) (release func(), refused Recorded)
}

// ChangeReservation is the owner of a change of the authority as a change asks
// it that its own owner makes: nothing is stopped for it.
type ChangeReservation interface {
	// HoldChange answers without waiting; false where another holds it.
	HoldChange(context.Context) (release func(), held bool)
}

// Admissions is what the desktop's own admissions say, as this process holds
// it. Closed answers from memory, without a lock: a drain asks it inside the
// settings turn. The facts are pushed by computer.desktop.facts,
// served in the order it was sent. A change runs as long as a stop takes, so the
// transport serves change, hold and release as Concurrent methods: none waits
// behind another, and none holds a push back.
type Admissions interface {
	// Closed reports a Quit or an installed update. It is set before Quit goes
	// on.
	Closed() bool
}

// AuthorityDesktop is the desktop as a command of the computer's owner and the hold
// of an update ask it.
type AuthorityDesktop interface {
	Admissions
	// Facts answers from memory.
	Facts() ResumeFacts
	// QuietForUpdate holds every task, edit and change of the connector off until
	// release, and every new command; false where one of them or a configuration
	// request is under way, or where that is not known. It never waits.
	QuietForUpdate() (release func(), ok bool)
}
