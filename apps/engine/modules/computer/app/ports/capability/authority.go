package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The owners around one change of the Computer's authority, as its owner uses
// them. Every one is in process: no step of a stop asks the desktop anything
// but what Admissions already holds.

// AuthorityRecordsStopParams is what the stopped document is written over.
type AuthorityRecordsStopParams struct {
	Selection settings.Selection
	At        time.Time
	// Admit records the intent before any save.
	Admit func(context.Context, journal.StopSettingsPlan) error
	// Current says the stop may still write. It is asked inside the turn.
	Current func() bool
}

type AuthorityRecordsStopResult struct {
	Recorded connector.Recorded
	Receipt  journal.StopSettingsReceipt
}

// AuthorityRecords is the settings document's owner as a change uses it.
type AuthorityRecords interface {
	SettingsRecord
	// RecordStop writes the stopped document of an original stop in one turn of that
	// owner. The receipt is that of a RecordDone alone.
	RecordStop(context.Context, AuthorityRecordsStopParams) *AuthorityRecordsStopResult
	// Miss tells that owner of a command of the computer's owner that is
	// refused before its change reaches the settings.
	Miss(context.Context)
	// Announce tells that owner of a change before anything is stopped for it,
	// and by unmade where it is then not made: refused says that the answer is a
	// refusal, and otherwise nobody knows what became of what was asked before
	// the change. The code unmade then returns, where there is one, says that a
	// restart may give back what was taken away.
	Announce(context.Context, request.Change) (unmade func(refused bool) (code string))
}

// AuthorityCodex is the settings document's owner as a command has a Codex checked
// and its result saved.
type AuthorityCodex interface {
	// Check runs the program, bounded, and waits for no change under way. Nothing is
	// saved or told by it. An error says that ctx ended, and the program with it.
	Check(context.Context, proof.CodexChoice) (CodexChecked, error)
}

// CodexChecked is what a check found, and the one change it asks for.
type CodexChecked struct {
	// Refused is why nothing ran: no Codex is saved, or the settings cannot be read.
	Refused string
	// Found is what was proven. Without it Failed says why nothing was.
	Found  *proof.Checked
	Failed domain.CodexCode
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

type AddParams struct {
	Facts    folder.Facts
	Addition authority.Addition
}

type FolderVerifyParams struct {
	Facts        folder.Facts
	Verification authority.Verification
}

type IdentifyResult struct {
	Identity authority.RootIdentity
	Unread   bool
}

// AuthorityFolders is the folders' owner as an admitted command has a folder
// approved or verified.
type AuthorityFolders interface {
	Add(context.Context, AddParams) (AuthorityAdded, error)
	Verify(context.Context, FolderVerifyParams) (connector.AuthorityVerified, error)
	// Identify says which directory stands at an approved path, as
	// ResumeFolders.Identify does.
	Identify(ctx context.Context, root string) (*IdentifyResult, error)
}

// AuthorityAdded names the approved folder.
type AuthorityAdded struct {
	connector.Recorded
	WorkspaceID string
	Revision    uint64
}

type AdvanceParams struct {
	ParentID string
	Phase    journal.StopPhase
	Closure  *journal.StopClosure
	Plan     *journal.StopSettingsPlan
	Saved    *journal.StopSettingsReceipt
	Cleanup  *journal.StopCleanupReceipt
}

type OriginalStopBeginResult struct {
	Entry journal.StopEntry
	First bool
}

// OriginalStops is the owner of the durable record of original stops.
type OriginalStops interface {
	Status(context.Context) (journal.StopLedger, error)
	// Begin grants permission to stop only for the first durable intent.
	Begin(context.Context, journal.StopRequest) (*OriginalStopBeginResult, error)
	Advance(context.Context, AdvanceParams) (journal.StopEntry, error)
}

// ConfirmedStop names a stop the lifecycle confirmed in this lifetime.
type ConfirmedStop struct {
	LifecycleID         string
	StopRevision        string
	PreparationRevision string
}

// ExecutionLifecycle is the owner of the processes that execute Computer
// calls, as a change of the authority asks about it: the owner of the
// connector's stops begins and confirms them. Its revisions are those of
// StartLifecycle: nothing is remembered of a Stop for its asker.
type ExecutionLifecycle interface {
	// HasUnconfirmedStop reports a stop that was asked for and never confirmed.
	HasUnconfirmedStop(context.Context) (bool, error)
	// ConfirmedStop is the confirmation of the Stop of that revision; nil
	// where there is none, or it is not the newest any more.
	ConfirmedStop(ctx context.Context, seen connector.StartRevision) *ConfirmedStop
}

// Closure is the original acknowledgement of one close of the connector.
type Closure struct {
	// Closed is false where the close answered that it did not close; the rest
	// then says nothing of a stopped connector.
	Closed            bool
	OperationID       string
	Digest            string
	BackendGeneration string
	RuntimeID         string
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
	// Binding is the running connector's; nil where none runs.
	Binding() *identity.Binding
}

// AuthoritySlot is the connector's one slot as a change of the authority uses
// it: its checks, and the change itself.
type AuthoritySlot interface {
	CheckSlot
	// Busy reports a task that holds the slot.
	Busy() bool
	// Claim takes the slot, so that no start, check or verification runs; nil
	// where another task holds it.
	Claim() func()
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

type TakeParams struct {
	Holder  Holder
	Command admission.Command
}

type TakeResult struct {
	Release func()
	Held    Held
}

// AuthorityReservation is the one reservation as the change of the authority
// takes it.
type AuthorityReservation interface {
	// Take takes it without waiting. A nil Release is a refusal, and Held says
	// who has it.
	Take(TakeParams) *TakeResult
	// Changing reports that somebody holds it now.
	Changing() bool
}

type ReserveKeyChangeResult struct {
	Release  func()
	Recorded connector.Recorded
}

// KeyReservation is the owner of a change of the authority as a connector key
// change asks it. A key change crosses the settings and the private file: it
// excludes a connector start and every authority change, and stops nothing.
type KeyReservation interface {
	// ReserveKeyChange answers without waiting. A nil Release is a refusal and
	// Recorded says which; otherwise Release ends the reservation.
	ReserveKeyChange(context.Context) *ReserveKeyChangeResult
}

// ChangeReservation is the owner of a change of the authority as a change asks
// it that its own owner makes: nothing is stopped for it.
type ChangeReservation interface {
	// HoldChange answers without waiting; nil where another holds it.
	HoldChange(context.Context) func()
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

// SettingsReservation shares one authority across reads and publications.
type SettingsReservation interface {
	// HoldSettled excludes a change until the withdrawn approval is served again.
	HoldSettled(context.Context) func()
	HoldChange(context.Context) func()
	// HoldPublication refuses a desktop publication while a change owns the authority.
	HoldPublication(context.Context) *HoldPublicationResult
	Changing() bool
}

// HoldPublicationResult carries the refusal code when Release is nil.
type HoldPublicationResult struct {
	Release func()
	Refused string
}
