package capability

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// FolderRecords is the settings document's owner as the folder commands use it.
// Every change is one turn of that owner.
type FolderRecords interface {
	// Current is the document, nil where the settings cannot be shown. It waits
	// for no turn.
	Current(context.Context) *document.Object
	Add(context.Context, settings.AddCommand) connector.Recorded
	Check(context.Context, settings.CheckCommand) connector.Recorded
	Bind(context.Context, settings.BindCommand) connector.Recorded
	Verify(context.Context, FolderVerification) connector.Recorded
	// Withdraw withdraws folders found gone or changed. closed is the
	// desktop's admission: once it is closed nothing is written.
	Withdraw(ctx context.Context, observations []settings.Observation, closed bool) connector.Recorded
	// MarkUnknown records that an edit of the workspace may have taken effect.
	MarkUnknown(ctx context.Context, workspaceID string) connector.Recorded
	// ClearEdit acknowledges an undelivered edit of the historical journal.
	ClearEdit(ctx context.Context, operationID string) connector.Recorded
	// ReleaseEdit ends the writer's hold of one admitted edit; without a hold
	// it does nothing.
	ReleaseEdit(ctx context.Context, operationID string)
}

// FolderVerification is one verification to record. A Revision narrows it: it
// is written over exactly that document or not at all.
type FolderVerification struct {
	Revision *uint64
	Command  settings.VerifyCommand
}

// FolderCheckCommand checks access to one approved folder. CheckID correlates the
// check with its saved witness and may be empty.
type FolderCheckCommand struct {
	WorkspaceID, CheckID string
	// Generation pins a guide check to the approval it was planned over.
	Generation *uint64
}

// FolderCheckResult is its answer.
type FolderCheckResult struct{ connector.Outcome }

// FolderReads are the bounded reads of saved roots, with one account of those
// that hang.
type FolderReads interface {
	// Read makes one read of root within bound. Its caller takes nothing from the
	// read where it answers an error.
	Read(ctx, bound context.Context, root string, read func(context.Context) error) error
	// Hangs reports a read of root that was left to run.
	Hangs(root string) bool
}

// FolderPublication is the root's publication as the folder commands use it. A
// refusal, which alone proves that nothing happened, is a *publication.Refusal,
// which folder.Unpublished answers in the folder commands' form; any other
// failure leaves the read or the edit open.
type FolderPublication interface {
	// Acknowledged is the receipt of the publication in force at the generation.
	// It renews nothing.
	Acknowledged(ctx context.Context, generation uint64) (wire.Publication, error)
	// Refresh renews the owner approval.
	Refresh(context.Context) error
	// Lease takes the approval of exactly that publication, so it reads nothing
	// once the publication is withdrawn or replaced.
	Lease(context.Context, wire.Publication) (CurrentOwnerApproval, error)
}

// FolderConnector says whether the connector process is running.
type FolderConnector interface {
	Running() bool
}

// FolderBrowser reads an approved folder under the exact approval published at
// the asked generation. A refusal of a lower owner is a *folder.Failure.
type FolderBrowser interface {
	Inspect(context.Context, FolderScope) (*FolderInspection, error)
	List(context.Context, FolderScope) (*FolderListing, error)
	Search(context.Context, FolderScope) (*FolderMatches, error)
	Snapshot(context.Context, FolderScope) (*FolderContent, error)
}

// FolderScope names what one read is of. Pattern is a search's.
type FolderScope struct {
	Generation                uint64
	WorkspaceID, RelativePath string
	Pattern                   string
}

// FolderRoot is the root a read found, as it measured it.
type FolderRoot struct{ Path, Device, Inode string }

// FolderInspection is the physical access of an approved root. Git is nil where
// there is nothing to approve.
type FolderInspection struct {
	Root             FolderRoot
	WritableByOthers bool
	Git              *authority.GitMetadata
}

// FolderListing is one bounded directory listing.
type FolderListing struct {
	Root      FolderRoot
	Entries   []string
	Truncated bool
}

// FolderMatches are the bounded matches of one search.
type FolderMatches struct {
	Root                       FolderRoot
	Matches                    []folder.Match
	ResultLimited, ScanLimited bool
}

// FolderContent identifies the raw bytes of one file and carries none.
type FolderContent struct {
	Root                      FolderRoot
	WorkspaceID, RelativePath string
	Bytes                     uint64
	SHA256                    string
}

// EditUnsent marks a failure of FolderEdits which proves that no edit was sent
// and nothing was written. Any other failure leaves both open.
var EditUnsent = errors.New("folder edit was not sent")

// FolderEdits is the owner of the one guarded edit: it saves the pending
// publication, sends the edit once and offers what became of it. No method
// repeats an edit.
type FolderEdits interface {
	// Ready reports an owner that can take an edit.
	Ready(context.Context) error
	Apply(context.Context, FolderEdit) (*FolderOffer, error)
	Observe(context.Context, folder.Pending) (*FolderOffer, error)
	Acknowledge(context.Context, FolderReceipt) error
}

// FolderEdit is one previewed edit with the owner's text.
type FolderEdit struct {
	OperationID               string
	Generation                uint64
	WorkspaceID, RelativePath string
	BeforeSHA256              string
	OldText, NewText          string
}

// FolderJournal reads what the desktop's own mutation journal, which this
// process never writes, says of an edit it admitted.
type FolderJournal interface {
	// Read answers nil where the journal proves it never admitted the edit, and
	// an error where it cannot say.
	Read(context.Context, folder.Pending) (*FolderRecorded, error)
}

// FolderRecorded is one record of that journal. Phase is prepared, completed,
// failed or outcome_unknown; Written is set where it is completed and Failure
// where it is failed or unknown.
type FolderRecorded struct {
	Phase   string
	Failure string
	Written *folder.Written
}

// FolderReceipt names one offered outcome for its acknowledgement.
type FolderReceipt struct {
	ID      string
	Pending folder.Pending
}

// FolderOffer is an outcome offered for delivery. An empty Phase is an edit
// that has no outcome yet. Written is set where the phase is completed and
// Failure where it is not.
type FolderOffer struct {
	Receipt     FolderReceipt
	OperationID string
	WorkspaceID string
	Phase       string
	Failure     string
	Written     *folder.Written
	// Retention is durable or memory_only.
	Retention string
}
