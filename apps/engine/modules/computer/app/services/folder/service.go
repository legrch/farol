// Package folder owns the owner's folder commands from the click to the saved
// result: the pick and the add of a folder, its check and verification, its
// withdrawal when it is gone, the reads of it and the one guarded edit. The
// desktop keeps the native pickers and dialogs and the display, and passes what
// only it knows as Facts.
//
// Every answer is done, refused (nothing was approved, recorded or sent) or
// unknown, which is never retried by itself. A code beside done is the answer
// the owner is given although something was recorded: a folder check that
// found the folder refused, or a verification that first withdrew its evidence.
//
// A command reads folders within one bound and then answers without what it did
// not get: a read of a volume that hangs cannot be cancelled. The bound covers no
// write and no edit.
//
// mu guards the pick, the preview, the receipts, the one edit under way, the
// folders being measured and the reads left to run. It is held over no write, no
// inspection, no read, no measurement and no edit; under it only the settings
// owner's snapshot and the edit owner's readiness are asked.
package folder

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Status is what became of one command.
type Status = connector.RecordStatus

const (
	Done    = connector.RecordDone
	Refused = connector.RecordRefused
	Unknown = connector.RecordUnknown
)

// Outcome is the answer to one command. Code is empty where it succeeded.
type Outcome struct {
	Status Status
	Code   string
}

// Facts are the desktop's admissions as it measured them for one call.
type Facts struct {
	// Connecting: the desktop reserved a connector operation.
	Connecting bool
	// Closed: a Quit or an installed update has closed admission.
	Closed bool
	// Editing: the desktop holds its reservation of a workspace change.
	Editing bool
}

// Dependencies are the owners around the folder commands.
type Dependencies struct {
	Records   capability.FolderRecords
	Roots     repo.FolderRoots
	Browser   capability.FolderBrowser
	Edits     capability.FolderEdits
	Journal   capability.FolderJournal
	Connector capability.FolderConnector
	// Slot is the connector's one operation, which a verification takes for as
	// long as it lasts; without one nothing is claimed.
	Slot capability.CheckSlot
	// Authority is held for as long as a withdrawal lasts. Every other change of
	// what is approved is asked for by its owner, which then holds it.
	Authority capability.ChangeReservation
	// BuildID is the build this process is.
	BuildID string
	// Home is the owner's home, whose credential stores are never approved.
	Home string
	// Now keeps its monotonic reading: a pick and a preview end by either clock.
	Now func() time.Time
	// NewID names a pick, a folder or a preview, in the form the settings file
	// and the window require of one: a version 4 UUID.
	NewID func() string
	// WithTimeout is the context function of that name, injected because this
	// layer may not reach it. It bounds a record write and the reads of folders.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// How long a record write may take once its request no longer bounds it.
const recordLimit = 10 * time.Second

// kept is the context of a record write, which is finished whatever becomes of
// the caller: ended between the save of the document and its serving, it would
// leave the two apart. The write has its own time limit instead.
func (s *Service) kept(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.deps.WithTimeout(context.WithoutCancel(ctx), recordLimit)
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// Service is the one owner of the folder commands.
type Service struct {
	deps     Dependencies
	mu       gate
	picked   *pick
	choosing *choice
	preview  *preview
	receipts map[string]capability.FolderReceipt
	editing  bool
	// measuring are the launch check's measurements under way, by root.
	measuring map[string]*measurement
	// left are the reads a command stopped waiting for that still run.
	left map[*reading]bool
}

// New composes the owner. Nothing is read or written.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, mu: make(gate, 1), receipts: map[string]capability.FolderReceipt{},
		measuring: map[string]*measurement{}, left: map[*reading]bool{}}
}

func done() Outcome               { return Outcome{Status: Done} }
func refused(code string) Outcome { return Outcome{Status: Refused, Code: code} }
func unknown(code string) Outcome { return Outcome{Status: Unknown, Code: code} }

// passed is the writer's own answer as this command's.
func passed(recorded connector.Recorded) Outcome {
	return Outcome{Status: recorded.Status, Code: recorded.Code}
}

// state is what the saved document says, false where it cannot be shown.
func (s *Service) state(ctx context.Context) (settings.State, bool) {
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return settings.State{}, false
	}
	state, err := settings.Read(current)
	return state, err == nil
}

// running reports a connector that holds the approval.
func (s *Service) running(facts Facts) bool {
	return facts.Connecting || s.deps.Connector.Running()
}

// cause is the code a failed inspection or list is judged by.
func cause(err error) string {
	var failure *rules.Failure
	if errors.As(err, &failure) {
		return rules.Causes.Code(failure.Code)
	}
	return rules.CodeReadFailed
}

// disclosed is the code of a failed search or snapshot: only a refusal names
// its own.
func disclosed(err error) string {
	var failure *rules.Failure
	if errors.As(err, &failure) && !failure.Unknown {
		return failure.Code
	}
	return rules.CodeReadFailed
}

// moment is a time as the settings file spells it.
func moment(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }
