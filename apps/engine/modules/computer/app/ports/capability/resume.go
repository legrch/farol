package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ResumeRecords is the settings document's owner as the automatic resume uses
// it.
type ResumeRecords interface {
	// Current is the document, nil where the settings cannot be shown. It waits
	// for no turn.
	Current(context.Context) *document.Object
	// Reread is the document as the file holds it now, read anew, which settles
	// what a write of unknown outcome left there; nil where it cannot be read.
	// An approval that such a write left unpublished is published with it.
	Reread(context.Context) *document.Object
	// Owed publishes such an approval where it may now, and reports whether one
	// stays unpublished: nothing would serve a connector that started then.
	Owed(context.Context) bool
	// RecordDrained publishes a confirmed stop Farol made itself: the runtime
	// stays saved, unreachable and owed back.
	RecordDrained(context.Context) Recorded
}

// ResumeChecks records what became of one folder's check. The resume only
// withdraws one.
type ResumeChecks interface {
	Check(context.Context, settings.CheckCommand) Recorded
}

// ResumeAnswer is what became of one command the resume sent to another owner.
// A refused one provably did nothing; a code beside RecordDone says the command
// was recorded and still did not succeed.
type ResumeAnswer struct {
	Status RecordStatus
	Code   string
	// Unread: a folder check did not read its folder in time and judged nothing.
	Unread bool
}

// ResumeConnector is the connector's owner as the automatic resume uses it.
type ResumeConnector interface {
	// State answers from memory.
	State() ResumeState
	// Start runs one start to its recorded end, under its own admissions.
	// Cancelling ctx ends the waiting, not the ownership: a start that was sent
	// is recorded before Start answers, and is never refused for the cancel.
	Start(ctx context.Context, repair, resume bool) ResumeAnswer
	// Stop is the drain of the running connector: done only where the stop is
	// confirmed, refused only where nothing was sent, unknown otherwise.
	Stop(context.Context) ResumeAnswer
}

// ResumeState is the connector process as this process holds it.
type ResumeState struct {
	Running bool
	// Unresolved: an effect of the connector has no confirmed end.
	Unresolved bool
	// Starting: a start is under way.
	Starting bool
}

// ResumeFolders is the folders' owner as the resume asks it.
type ResumeFolders interface {
	// Verify is the ordinary check of one folder, under its ordinary
	// admissions. While the authority reservation is held it refuses with
	// AUTHORITY_CHANGE_IN_PROGRESS.
	Verify(context.Context, ResumeVerification) ResumeAnswer
	// Identify says which directory stands at an approved path, within the bound
	// of a folder read. unread: it was not measured in time, so nothing was
	// found out about it.
	Identify(ctx context.Context, root string) (identity authority.RootIdentity, unread bool, err error)
}

// ResumeVerification is one check the resume asks for. A Revision narrows it to
// exactly that document; Confirms makes it Farol's own check, which confirms the
// measured folder and binds or grants nothing.
type ResumeVerification struct {
	WorkspaceID string
	Revision    *uint64
	Confirms    *authority.RootIdentity
}

// ResumeDesktop is what only the desktop knows, and the one thing it is told.
type ResumeDesktop interface {
	// Facts answers from memory.
	Facts() ResumeFacts
	// Quiet holds every task and edit off until release, in the one step they
	// are taken in; false where a task, an edit, an Agent or a configuration
	// request is under way, or nothing is admitted. It never waits.
	Quiet() (release func(), ok bool)
	// Changed says that what the window shows about a file mark moved. It never
	// blocks and never calls back.
	Changed()
}

// ResumeFacts are the desktop's admissions at one moment.
type ResumeFacts struct {
	// Closed: Quit or an installed update has closed admission.
	Closed bool
	// Agent: a native Agent is working.
	Agent bool
	// Editing: a workspace change is reserved.
	Editing bool
	// Task: a ChatGPT or Codex host task may be using a running connector.
	Task bool
}

// ResumeHold is one reservation a quiet drain takes: the authority's or the
// connector's one slot.
type ResumeHold interface {
	// Held reports that it is taken.
	Held() bool
	// Hold takes it, or answers false where it is taken or admission is closed.
	// It never waits.
	Hold() (release func(), ok bool)
}
