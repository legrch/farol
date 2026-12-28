// Package settings is the owner of the settings document: it reads it, admits
// one change at a time, runs every invalidation, stops serving an approval
// before it is replaced, writes, reads back and publishes. A change is done,
// refused (nothing was written) or unknown. All three are results, each with
// the document as it then stands; no method answers one as an error.
package settings

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Status is what became of one change.
type Status uint8

const (
	// Done: the document holds the change.
	Done Status = iota + 1
	// Refused: provably nothing was written.
	Refused
	// Unknown: the change may be saved or served. It is never retried.
	Unknown
)

// The codes of the answers, as the desktop has always spelled them.
const (
	codeUnavailable = "SETTINGS_UNAVAILABLE"
	codeInvalid     = "SETTINGS_INPUT_INVALID"
	codeIncomplete  = "SETUP_INCOMPLETE"
	codeAuthority   = "AUTHORITY_CHANGE_IN_PROGRESS"
	codeWriteFailed = "SETTINGS_WRITE_FAILED"
	// What a saved write which only takes away says where the withdrawal before
	// it failed: the engine serves nothing, or cannot say even that.
	codeHeld          = "SETTINGS_SAVED_ACCESS_HELD"
	codeServed        = "SETTINGS_SAVED_ACCESS_UNPROVEN"
	codeReadFailed    = "SETTINGS_READ_FAILED"
	codeUncertain     = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	codeNotPending    = "WORKSPACE_MUTATION_NOT_PENDING"
	codeLeaseLost     = "WORKSPACE_MUTATION_PROMOTION_PENDING"
	codeAlreadyServed = "COMPUTER_AUTHORITY_ALREADY_BOUND"
	// What the owner took away is neither saved, or not known as saved, nor
	// marked: this engine withholds it, and the next start of Farol may not.
	codeNotSavedHeldHere    = "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART"
	codeUnconfirmedHeldHere = "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART"
)

var heldHere = map[Status]string{Refused: codeNotSavedHeldHere, Unknown: codeUnconfirmedHeldHere}

// refusals are what a rule may answer with. Another one means the rule
// could not read the request: no rule ruled.
var refusals = map[string]bool{
	codeInvalid: true, codeAuthority: true, codeUncertain: true,
	"WORKSPACE_SELECTION_PROTECTED": true, "WORKSPACE_NOT_FOUND": true, "WORKSPACE_ROOT_CHANGED": true,
	"WORKSPACE_LIMIT_REACHED": true, "WORKSPACE_VERIFICATION_FAILED": true, "CODEX_HOST_INCOMPATIBLE": true,
	"CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN": true, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED": true,
}

var (
	errFenced     = errors.New("TASK_SETTINGS_SOURCE_CHANGED")
	errIncomplete = errors.New("SETUP_INCOMPLETE")
	errLease      = errors.New("WORKSPACE_MUTATION_PROMOTION_PENDING")
	errQuit       = errors.New("AUTHORITY_CHANGE_IN_PROGRESS")
	errReadBack   = errors.New("SETTINGS_READ_BACK_FAILED")
	errMissing    = errors.New("the settings document of an approved profile is missing")
	errTasks      = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// Outcome is the answer to one change, with the document as it now stands.
// Document is nil where the settings cannot be shown.
type Outcome struct {
	Status   Status
	Code     string
	Document *document.Object
	// Sequence orders this answer among every state the owner has shown.
	Sequence uint64
	// Error, Held, Withheld and Served belong to that same state.
	Error    string
	Held     string
	Withheld bool
	Served   peer.Served
	// SourceChanged says a credential settlement found another durable document.
	SourceChanged bool
}

// Dependencies are the owners around the document. Leases may be absent: then
// nothing excludes a guarded edit from an update.
type Dependencies struct {
	Documents repo.Documents
	// Held is the mark of what the owner took away and is not known as saved. It
	// may be absent: then only this service withholds that, and says so.
	Held repo.HeldMark
	// Timers bound the waiting for that mark.
	Timers client.Timers
	// History is asked before a first document is saved over none.
	History repo.DocumentHistory
	// Stops is asked whether a pending original Stop refuses every serving call
	// now, so that none is tried. It may be absent.
	Stops  repo.StopRestriction
	Tasks  peer.DocumentTasks
	Models peer.DocumentModels
	Leases peer.DocumentLeases
	// NewID names the computer of a first run.
	NewID func() string
	// Delivery says a guarded edit's delivery uses this writer, so that a lost
	// serving answer fences it.
	Delivery bool
	// WithTimeout is the context function of that name, injected because this
	// layer may not reach it. It bounds the withdrawal of a lost writer.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	// Hold takes the authority where no change or stop holds it, without waiting
	// for it, for an owed publication. Without it none is made again.
	Hold func(context.Context) (release func(), ok bool)
	// Now paces the asking of a volume that had no room.
	Now func() time.Time
	// Publication takes the authority for a publication the desktop asks for, or
	// answers the code of what refuses it. What a write publishes is made under the
	// rules of that write. Without it nothing excludes one.
	Publication func(context.Context) (release func(), refused string)
	// Changing reports a change under way that writes the settings later than it
	// began. Without it nothing does.
	Changing func() bool
	// BuildID is the running build, over which a first Finish is judged.
	BuildID string
	// Work begins one record of the desktop, false while an update holds the
	// authority. Without it nothing refuses one.
	Work func() (leave func(), begun bool)
	// Codex checks the chosen Codex, by itself once in this engine, and each that a
	// command of the owner names. Without it none is checked.
	Codex peer.CodexProbe
	// CodexFiles looks at where a path leads after such a command. Without it nobody
	// can say that the saved Codex is gone.
	CodexFiles client.CodexFiles
	// Refusals is told which schema proof refused in a check. It may be absent.
	Refusals capability.CodexLog
}

// Service is the one writer of the settings document.
type Service struct {
	deps Dependencies
	// turn admits one owner change at a time, with its checks, through to the
	// write. It is taken before mu and never while mu is held.
	turn gate
	// mu guards what is read without a turn.
	mu gate
	// served is what the publication served at the last mark.
	served peer.Served
	held   *document.Object
	// saved is the document as the file has it, as far as it was read. held may
	// lack what a host check or an older build's settings withdrew unsaved.
	saved *document.Object
	fault string
	// holding says that a reduction was saved over a withdrawal that failed: the
	// code of that answer, shown until this engine ends.
	holding string
	// withheld is what the asked documents say of the held one; see judge.
	withheld bool
	floor    uint64
	fenced   bool
	// sequence counts the states shown; changed is closed at each one.
	sequence uint64
	changed  chan struct{}
	quiet    bool
	// measured is what is held of the Codex beside the document.
	measured measurement
	// probing is the check that measures it without being asked.
	probing probing
	// picks orders the checks that commands of the owner asked for.
	picks picking
	// leases are the holds of admitted edits. A hold ends without a turn.
	leases map[string]peer.DocumentLease
	// owed says a write withdrew the approval and published none. It is not
	// tried while heldBack, as the file would give back what a write was to take
	// away, nor before retry. One Restore of it at a time runs beside a caller
	// (restoring, closed as it ends). stopped ends that and the check of the chosen
	// Codex.
	owed      bool
	heldBack  bool
	retry     time.Time
	restoring chan struct{}
	stopped   bool
	// unmarked says that the mark could not be brought to what it is to say; it is
	// tried again beside the window's asking, not before remark.
	unmarked bool
	remark   time.Time
	// The rest is read and written inside a turn.
	authority peer.DocumentAuthority
	// withdrawn says the approval is withdrawn and no publication used it.
	withdrawn bool
	// asked are the reductions that are not known as saved: what is published
	// gives no more than any of them; see held.go.
	asked []reduction
	// announced is the owner's reduction under way. recalled says the mark was
	// read, onDisk what it was last given to say, and recorded that it does.
	announced          *settings.Reduction
	recalled, recorded bool
	onDisk             settings.HeldAccess
	// marking is the call to the mark that is under way, or not yet taken in.
	marking *marking
	// inherited says that asked holds a change of the engine before this one, or
	// one that is not known: what is published may still be there.
	inherited bool
	// unread says a write was submitted and the file was never read back: the
	// document held is then only what is shown.
	unread bool
	cut    *cut
	// doubted is the failure of a withdrawal that the protected state may or
	// may not hold. No serving call is made after it; the engine's own hold
	// stands, and what only takes away is still saved.
	doubted error
}

// cut is the one withdrawal a fence makes, with its answer.
type cut struct{ err error }

// New composes the owner. Nothing is read until Initialize.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, turn: make(gate, 1), mu: make(gate, 1), fault: codeReadFailed,
		sequence: 1, changed: make(chan struct{}), served: peer.Served{Kind: peer.ServedNone},
		leases: map[string]peer.DocumentLease{}}
}

// AttachCommand hands over the one serving authority.
type AttachCommand struct{ Authority peer.DocumentAuthority }

// AttachResult is its answer.
type AttachResult struct{ Outcome }

// Attach binds the serving authority, once, before any change is admitted.
func (s *Service) Attach(_ context.Context, command AttachCommand) (*AttachResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if s.authority != nil || command.Authority == nil {
		return &AttachResult{s.refused(codeAlreadyServed)}, nil
	}
	// mark reads it, also outside a turn.
	s.mu.lock()
	s.authority = command.Authority
	s.mu.unlock()
	return &AttachResult{s.done()}, nil
}

// SnapshotQuery asks for the document.
type SnapshotQuery struct{}

// SnapshotResult is the document, or why it cannot be shown.
type SnapshotResult struct {
	Document *document.Object
	Error    string
	Held     string
	// Withheld says that the document grants what a refused write was to take
	// away, so that it is not published until that is settled.
	Withheld bool
	// Unread says that the file may hold another document than this one: a write
	// was sent and never read back.
	Unread   bool
	Sequence uint64
	Served   peer.Served
}

// Snapshot answers the current document without waiting for a turn.
func (s *Service) Snapshot(context.Context, SnapshotQuery) (*SnapshotResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	return s.shown(), nil
}

// shown is the current document under the floor, or why there is none, with
// its place in the order of shown states. The caller holds mu.
func (s *Service) shown() *SnapshotResult {
	if s.held == nil {
		return &SnapshotResult{Error: s.fault, Held: s.holding, Withheld: s.withheld, Sequence: s.sequence, Served: s.served}
	}
	return &SnapshotResult{Document: settings.Floored(s.held, s.floor), Held: s.holding, Withheld: s.withheld, Unread: s.unread, Sequence: s.sequence, Served: s.served}
}

// mark records that what is shown changed. The caller holds mu.
func (s *Service) mark() {
	if s.authority != nil {
		s.served = s.authority.Served()
	}
	s.sequence++
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Service) done() Outcome { return s.outcome(Done, "") }

func (s *Service) refused(code string) Outcome { return s.outcome(Refused, code) }

func (s *Service) unknown(code string) Outcome { return s.outcome(Unknown, code) }

func (s *Service) outcome(status Status, code string) Outcome {
	s.mu.lock()
	defer s.mu.unlock()
	shown := s.shown()
	return Outcome{Status: status, Code: code, Document: shown.Document, Sequence: shown.Sequence, Error: shown.Error, Held: shown.Held, Withheld: shown.Withheld, Served: shown.Served}
}

// current is the saved document, without the floor.
func (s *Service) current() *document.Object {
	s.mu.lock()
	defer s.mu.unlock()
	return s.held
}

// inFile is the document as the file has it, nil where nobody can say.
func (s *Service) inFile() *document.Object {
	if s.unread {
		return nil
	}
	s.mu.lock()
	defer s.mu.unlock()
	if s.fenced || s.held == nil {
		return nil
	}
	return s.saved
}

func (s *Service) floored(d *document.Object) *document.Object {
	s.mu.lock()
	defer s.mu.unlock()
	return settings.Floored(d, s.floor)
}

func (s *Service) lost() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.fenced
}

// adopt takes exactly this document as the current one. false says the writer
// was marked lost meanwhile and keeps none: the mark and the adoption are one.
func (s *Service) adopt(d *document.Object) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.take(d, d)
}

// take has held as the current document, over the one the file has, for a caller
// that holds mu.
func (s *Service) take(held, saved *document.Object) bool {
	if s.fenced {
		return false
	}
	s.held, s.saved, s.fault = held, saved, ""
	s.unread = false
	s.mark()
	return true
}

// reread adopts a document read again after a write, as a load reads it: what
// a load withdraws is withdrawn, under the floor, and nothing is migrated or
// written. The floor and the adoption are one. saved is what the file has, and
// unread says that nobody can say so.
func (s *Service) reread(d, saved *document.Object, unread bool) bool {
	s.mu.lock()
	defer s.mu.unlock()
	taken := s.take(s.invalidated(d), saved)
	s.unread = taken && unread
	return taken
}

// invalidated is the document without what settings of an older build may not
// grant, under the floor that keeps it so. The caller holds mu.
func (s *Service) invalidated(d *document.Object) *document.Object {
	if !s.fenced && settings.Withdrawable(d) {
		without := settings.Withdrawn(d)
		s.floor = settings.Floor(d, without, s.floor)
		d = without
	}
	return settings.Floored(d, s.floor)
}

// readable says the held document may be judged, served and saved over. After a
// write that was never read back the file is read once more; the change itself
// is never sent again. The caller holds the turn.
func (s *Service) readable() bool {
	// A lost writer holds no document, and every caller refuses that itself.
	return !s.unread || s.lost() || s.again()
}

// again reads the file as it now stands and adopts it, false where it cannot.
// The caller holds the turn.
func (s *Service) again() bool {
	saved, err := s.deps.Documents.Load()
	if err != nil || saved == nil {
		return false
	}
	return s.reread(saved, saved, false)
}

// lose records a write whose outcome is unknown. It takes no turn: a fence
// marks the loss while a write is still under way.
func (s *Service) lose() {
	s.mu.lock()
	s.fenced, s.held, s.fault = true, nil, codeReadFailed
	s.mark()
	s.mu.unlock()
	s.deps.Documents.Fence()
}

// unmoved refuses a document that is no longer the current one, or a fenced
// writer.
func (s *Service) unmoved(expected *document.Object) error {
	s.mu.lock()
	defer s.mu.unlock()
	if s.held != expected || s.fenced {
		return errFenced
	}
	return nil
}
