package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// SelfTestAttachment is one connector slot with the three facts about its
// presence the self-test reads. Two values are equal exactly when they are the
// same connector incarnation.
type SelfTestAttachment interface {
	Slot
	// Present, Guarded and Attached report a slot at all, its publication
	// guard and its execution route.
	Present() bool
	Guarded() bool
	Attached() bool
}

// SelfTestRun is the self-test run one mutation or command belongs to, as its
// owner admits it. It never weakens ordinary connector admission. A command
// reads only Workspace, Owner and Owns.
type SelfTestRun struct {
	// Workspace and OperationID are the run's workspace and scratch
	// operation; Owner is the run its ledger record keeps.
	Workspace, OperationID string
	Owner                  *repo.RunToken
	// Native is the workspace bound to the run's scratch, Generation the
	// Computer generation the scratch was created under.
	Native     store.MutableWorkspace
	Generation uint64
	// Bound reports the workspace and the request the run's own scratch
	// check.
	Bound bool
	// Owns reports, with the ledger lock held, whether the run owns
	// admission now.
	Owns func() bool
}

// SelfTestParent is the diagnostic parent of the self-test as the ledger asks it
// before it judges its own retirement.
type SelfTestParent interface {
	// CloseParent closes the parent's admission for good. Only idle without an
	// error confirms that no parent is live or of an unknown end.
	CloseParent(context.Context) (idle bool, err error)
}

// SelfTestEngine is the ordinary owner engine of one scratch operation: its one
// creation through a stage, the observation of its own record, and the one
// removal of the empty scratch or of the scratch with its one file. An answer can
// stand beside an error.
type SelfTestEngine interface {
	Create(ctx context.Context, workspace string, stage store.StagedMutableWorkspace) (*selftest.Scratch, error)
	Observe(ctx context.Context, workspace, path string) (*selftest.Scratch, error)
	Remove(ctx context.Context, workspace string, worker store.ScratchCleanupWorkspace) (*selftest.Removal, error)
	RemoveFile(ctx context.Context, workspace string, inventory mutation.ScratchFileInventory, directory store.ScratchDirectoryCustody, file store.ScratchFileCustody, worker store.ScratchFileCleanupWorkspace) (*selftest.Removal, error)
}

// SelfTestEngines builds the owner engine of a generation over a workspace.
type SelfTestEngines func(ctx context.Context, generation uint64, native store.MutableWorkspace) (SelfTestEngine, error)

// SelfTestScratches is the owner of the mutations as the self-test asks it for
// its scratch folder.
type SelfTestScratches interface {
	// Authorize refreshes the current approval and resolves the settings
	// authority of publication, then answers the engines of operation under it.
	Authorize(ctx context.Context, operation string, publication connector.Publication) (SelfTestEngines, error)
	// Observe reads the stored record of operation alone, for one no engine of
	// this runtime created.
	Observe(ctx context.Context, operation string, generation uint64, workspace, path string) (*selftest.Scratch, error)
}

// SelfTestFiles is the owner of the mutations as the self-test asks it for the
// files of one connector slot. Its errors are its own: composition classifies
// them.
type SelfTestFiles interface {
	// Mutate makes one mutation under operation and call as run's own check.
	Mutate(ctx context.Context, operation, call string, request client.SelfTestFileInput, run SelfTestRun) (*selftest.Outcome, error)
	// Observe reads operation's durable outcome for path.
	Observe(ctx context.Context, operation, workspace, path string) (*selftest.Outcome, error)
	// Disclosure admits one read lease on the slot.
	Disclosure(context.Context) (CurrentMutationObservation, error)
}

// SelfTestCommands is the owner of the commands as the self-test asks it for
// the foreground process of one shell check.
type SelfTestCommands interface {
	// Select keeps the slot's execution and the shell selection as they are
	// now, and starts nothing. False where no shell was composed.
	Select(client.SelfTestCommand) (SelfTestProcess, bool)
}

// SelfTestProcess is one selected process. Start, for run when it is set, Read
// and Cancel each make one call under the execution it was selected with; it
// is the caller that starts and cancels at most once. Every error is a
// *mutation.SelfTestShellFailure.
type SelfTestProcess interface {
	Start(ctx context.Context, run *SelfTestRun) (*client.SelfTestShellStarted, error)
	Read(ctx context.Context, handle string) (*client.SelfTestShellRead, error)
	Cancel(ctx context.Context, handle string) (*client.SelfTestShellCancelled, error)
}

// SelfTestChecks is the owner of the workspaces as the self-test asks it for
// the checks of one connector slot.
type SelfTestChecks interface {
	// Bound reports the slot's workspace can serve kind over a run's fixture
	// custody.
	Bound(client.SelfTestCheckKind) bool
	// Check makes one check's call and answers its content-free facts.
	Check(context.Context, client.SelfTestCheckInput) (*client.SelfTestCheck, error)
}

// SelfTestCall is one check as the slot's route is asked for it: over the
// check's own workspace, for the binding and generation of the slot's execution
// and the capability the check needs.
type SelfTestCall struct {
	Workspace  store.Workspace
	Binding    peer.TaskBinding
	Generation uint64
	Capability authority.Capability
	Input      client.SelfTestCheckInput
}

// SelfTestCalls makes one check's call on the slot's route as it is then. Its
// errors are classified.
type SelfTestCalls func(context.Context, SelfTestCall) (*client.SelfTestCheck, error)
