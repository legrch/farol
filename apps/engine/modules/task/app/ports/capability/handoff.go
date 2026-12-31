package capability

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ErrHandoffHeld answers for an operation that another call is still running.
// Its outcome is not known yet, so it is never a refusal.
var ErrHandoffHeld = errors.New("TASK_OPERATION_IN_PROGRESS")

// HandoffCaller asks whether the participant that made a call may still make it:
// the publication of its slot and the lease of the call. Nil means it may. It
// waits for no task, journal or provider. It is asked before every change that
// is sent and before an answer is given; once a change was sent, recording it
// does not ask. So a Stop sends nothing further, and the answer of a read under
// way is withheld.
type HandoffCaller func(context.Context) error

// HandoffParty is who asks for one operation, with what tells whether they still
// may. Caller is asked before every change that is sent and before an answer is
// given. Project answers for a folder. Grants is the route a change goes over: the
// saved one for a connector, a way of their own for the owner.
type HandoffParty struct {
	Caller  HandoffCaller
	Project ProjectAccess
	Grants  HandoffGrants
}

// HandoffGrant is what one read of the live publication found. The owner issues
// it; the caller of a task method is another party and can change none of it.
type HandoffGrant struct {
	ComputerGeneration uint64
	Origin             codex.ProfileOrigin
	Selection          client.ProfileSelection
	// Authority rechecks exactly this read against the live publication.
	Authority peer.Authority
	// RecheckJournal proves visibility only. It cannot authorize provider access.
	RecheckJournal          func(context.Context, task.Binding) error
	Sandbox, ApprovalPolicy string
	ExpiresAt               time.Time
	// See and Control are separate rights. A route that names no right gives
	// neither.
	See, Control bool
	// Stored is a grant that reads stored work and executes nothing: the folder of
	// it need only be one that may be read.
	Stored bool
	// Capabilities are the actions qualified for the selected host.
	Capabilities task.Capabilities
}

// HandoffGrants reads the live publication on every call. Without a current
// route it answers task.ErrUnavailable.
type HandoffGrants interface {
	Current(context.Context) (*HandoffGrant, error)
}

// AgentGrants grants an agent work on a project that no saved route names. Each
// call reads the publication as it is now.
type AgentGrants interface {
	// Execute grants work on the candidate and the reading of it.
	Execute(context.Context, publication.Candidate) (*HandoffGrant, error)
	// Journal grants only stored work of the binding to be read.
	Journal(context.Context, task.Binding) (*HandoffGrant, error)
}

// HandoffEffect is one change of one task. DispatchID is the turn the caller saw;
// Selection belongs to a create. Expected and Replaces belong to a cancel; Replaces
// is the pending operation whose place it takes, if there is one.
type HandoffEffect struct {
	Action                                   task.Action
	OperationID, TaskID, DispatchID, Message string
	Selection                                task.Selection
	Expected                                 task.Reference
	Replaces                                 string
}

// HandoffTurn is one turn of a task over one client.
type HandoffTurn interface {
	// Apply runs the effect, or answers a stored one with its receipt.
	Apply(context.Context, HandoffEffect) (task.Receipt, error)
	// Observe reads one exact turn. It, NewTurn and Steered leave their call the
	// time to settle and to answer.
	Observe(context.Context, task.Binding, task.Reference) (client.Observation, error)
	// Lifecycle reads where one exact turn stands and nothing it holds. It is
	// what a lost message or stop is judged by before the turn is searched.
	Lifecycle(context.Context, task.Binding, task.Reference) (task.Lifecycle, error)
	// NewTurn looks for the turn that a send without an answer started after
	// known, which names no turn when its thread was new. MessageID is what that
	// send named its message, its operation ID. Not found says that the thread was
	// read and does not tell, never that there is no turn: Codex may still run what
	// it took. A thread that could not be read is task.ErrUnknown.
	NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (turnID string, found bool, err error)
	// Steered looks in the turn for the message that steered it. Not found is a
	// whole read without it. A read that failed or was cut short is
	// task.ErrUnknown, and a Codex that names no message is task.ErrUnsupported.
	Steered(ctx context.Context, binding task.Binding, turn task.Reference, messageID string) (found bool, err error)
}

// HandoffTurns composes a turn. Over an effect client the turn owns the
// route's admission; over the observing client it only reads and replays.
type HandoffTurns interface {
	Build(route repo.SelectedJournal, over client.ProfileClient, authority peer.Authority, effects bool) (HandoffTurn, error)
}

// HandoffScope is the turn a call is about, under the grant it was read with.
type HandoffScope struct {
	Grant *HandoffGrant
	Turn  task.CurrentBinding
}

// HandoffLifetime serves tasks that no Chat turn started, over the one journal
// and the one set of clients of a profile lifetime.
type HandoffLifetime interface {
	// Claim takes an operation for one call and keeps its caller for the check
	// before the provider is written to. It refuses with ErrHandoffHeld.
	Claim(operationID string, caller HandoffCaller) (release func(), err error)
	// Claimed reports an operation still held by a caller.
	Claimed(operationID string) bool
	// Hold lets one change or observation in at a time, so that what was read
	// from the journal still holds when the next intent is stored.
	Hold(context.Context) (release func(), err error)
	// TryHold is Hold without the wait: nil while another call is inside.
	TryHold(context.Context) (release func())
	// Dispatch runs a claimed effect once, to its end also when the call that
	// asked is gone: a write the journal cannot finish fences it. An answer means
	// the intent is in the journal; an error other than task.ErrUnknown means
	// nothing happened. A cancel needs no client that worked before, and a
	// continue may get a later epoch than the scope names.
	Dispatch(context.Context, HandoffScope, HandoffEffect) (task.Receipt, error)
	// Read runs read over the observing client, which cannot change a task. A
	// client answers task.ErrUnknown when it cannot read, and connects only once,
	// so read then runs again over a new one unless it had that already. Its context
	// ends with the call: whoever uses the route takes one that does not, for a
	// write or a read of the journal that is cut short fences it.
	Read(ctx context.Context, scope HandoffScope, read func(context.Context, HandoffTurn, repo.SelectedJournal) error) error
	// Evidence reads what one exact ended turn reported, over a client opened for
	// this read alone and closed after it. It takes no turn at the turnstile.
	Evidence(ctx context.Context, scope HandoffScope, at task.Reference) (task.TurnEvidence, error)
	// Standing says whether this run still holds the turn's admission. An unknown
	// outcome ends it for the run, also when the outcome is learned later.
	Standing(context.Context, task.CurrentBinding) bool
}
