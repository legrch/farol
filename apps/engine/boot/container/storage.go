package container

import (
	"context"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	chatsaved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatoperation "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	preparedtask "github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	turnclock "github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	chatlease "github.com/legrch/farol/apps/engine/modules/chat/infra/lease"
	fencepeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/fence"
	savedrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/conversation"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	fencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	fencect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	memberrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	receiptrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/receipt"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	selectionrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/selection"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/socket"
)

// computerAuthority is the launch root under a state directory that the
// connector, its processes and the context owner share. The desktop app names
// it the same.
func computerAuthority(directory string) string {
	return filepath.Join(directory, "secure-mcp-connector", "computer-authority")
}

// launchOwners are the owners of one launch root: the one fence, which the
// context owner raises and every member's call is admitted by, and the one
// lifetime.
type launchOwners struct {
	fence    *fencesvc.Service
	lifetime *lifecyclesvc.Service
	// kept holds the drain the desktop takes of the same fence.
	kept *fencesvc.Kept
	// receipts is the one store of the root's verification receipt: whatever is
	// composed over that file takes this one, and with it its lock.
	receipts computerrepo.VerificationReceipt
}

func newExecutionFence(directory string) (*fencesvc.Service, error) {
	files, err := fencerepo.New(computerAuthority(directory))
	if err != nil {
		return nil, err
	}
	return fencesvc.New(files, time.Now), nil
}

func newLaunchOwners(directory string) (launchOwners, error) {
	fence, err := newExecutionFence(directory)
	if err != nil {
		return launchOwners{}, err
	}
	markers, err := lifecyclerepo.New(computerAuthority(directory))
	if err != nil {
		return launchOwners{}, err
	}
	lifetime, err := lifecyclesvc.New(markers, fencesvc.Borrow(fence))
	if err != nil {
		return launchOwners{}, err
	}
	receipts, err := receiptrepo.Open(computerAuthority(directory))
	if err != nil {
		return launchOwners{}, err
	}
	return launchOwners{fence, lifetime, fencesvc.Keep(fence, mutationrepo.Retired{Root: computerAuthority(directory)}), receipts}, nil
}

func (r *owners) openLaunchRoot(directory string) (err error) {
	r.launch, err = newLaunchOwners(directory)
	return err
}

// fences is the launch root's fence as the context owner raises it. A launch
// without a state directory builds no context owner and never asks.
func (l launchOwners) fences(string) (client.ContextFences, error) {
	return fencepeer.New(fencect.New(l.fence)), nil
}

// members admits the connections of the connector to the launch root. A launch
// without a state directory has the owners of no root, which admit none. work
// begins a change or a command, nil where no update is ever asked of these members.
func (l launchOwners) members(work func() (func(), bool)) socket.Sessions {
	return memberrpc.Sessions(func() *lifecyclesvc.Connection {
		return lifecyclesvc.Connect(l.lifetime, lifecyclesvc.ConnectionDependencies{
			Gate: &sync.Mutex{}, Fence: fencesvc.Borrow(l.fence), Timers: systemclock.System{}, Work: work})
	}, bind.Member)
}

// publishedMethods is the modules' closed list of what a connector's socket may serve.
func publishedMethods() (socket.Published, error) {
	return socket.Publish(connectorrpc.Published(), auditrpc.Published(), selectionrpc.Published(), handoffrpc.Published())
}

// DialConnector starts connector endpoints whose every connection is a member.
func DialConnector(members socket.Sessions) (func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), error) {
	published, err := publishedMethods()
	if err != nil {
		return nil, err
	}
	return connectorrpc.Listen(published, members), nil
}

// LaunchRoot is the launch root of one state directory as a composition that
// serves a connector's member itself takes it: the root's owner, which prepares
// a launch for the member, the sessions that admit members to it and what the
// desktop asks of it.
func LaunchRoot(directory string) (lifecyclesvc.Launch, socket.Sessions, map[string]envelope.Method, error) {
	launch, err := newLaunchOwners(directory)
	if err != nil {
		return lifecyclesvc.Launch{}, nil, nil, err
	}
	asked, err := invocation.Open(bind.Launch(launch.lifetime, launch.fence, launch.kept))
	return lifecyclesvc.Launch{Owner: launch.lifetime}, launch.members(nil), asked, err
}

// ContextFences is the execution fence of one state directory as the context
// owner raises it, for a composition that serves the context owner alone.
func ContextFences(directory string) (client.ContextFences, error) {
	fence, err := newExecutionFence(directory)
	if err != nil {
		return nil, err
	}
	return fencepeer.New(fencect.New(fence)), nil
}

// storageArea is what one start keeps on disk: the profile roots and the owners
// over them.
type storageArea struct {
	buildID, generation string
	launch              launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
	owned               *owners
	// computer and chat are the profile roots the start verified; a fresh
	// session replaces chat.
	computer, chat profile.Root
	stageOwners    assembly.Lazy[*stageinfra.Owner]
}

// binding is who the Access Store belongs to.
func (a *storageArea) binding() accessrepo.Binding {
	return accessrepo.Binding{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID, ComputerID: a.launch.ComputerID}
}

func (a *storageArea) journalRoot() chatrepo.Root {
	return chatrepo.Root{Path: a.chat.Path, ProfileID: a.chat.ProfileID, Device: a.chat.Device, Inode: a.chat.Inode, OwnerUID: a.chat.OwnerUID}
}

func (a *storageArea) journalLimits() chatrepo.Limits {
	return chatrepo.Limits{Bytes: 1048576, Records: 4096}
}

// openJournal opens this start's journal the one way Chat selects for it.
func (a *storageArea) openJournal(ctx context.Context, chats *chatArea) error {
	return chathandoff.OpenJournal(ctx, chathandoff.JournalCommand{Fresh: a.owned.fresh != nil, HostLifetimeID: a.launch.HostLifetimeID,
		Strict: func(ctx context.Context) (err error) {
			a.owned.journal, err = chatrepo.New(ctx, a.journalRoot(), a.journalLimits())
			return err
		},
		Handoff: func(ctx context.Context) error { return a.openHandoff(ctx, chats) }})
}

// openHandoff opens this backend's handoff, wires its retirement, then opens
// the journal through the handoff owner's rule and keeps the history origin of
// a consumed predecessor. The repository is recorded from its construction, so
// a later failure still closes it.
func (a *storageArea) openHandoff(ctx context.Context, chats *chatArea) error {
	roots := handoffrepo.RootsOf(a.launch.Profile, a.chat, chathandoff.RecordValidator{})
	var err error
	a.owned.handoffRepo, err = handoffrepo.New(ctx, roots)
	if err != nil {
		return err
	}
	owner, err := chathandoff.New(a.owned.handoffRepo)
	if err != nil {
		return err
	}
	binding := handoff.Binding{ProfileID: roots.ProfileID, BackendGeneration: a.generation, BuildID: a.buildID, HostLifetimeID: a.launch.HostLifetimeID, ChildLaunchID: a.launch.ChildLaunchID, ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity}
	chats.handoffs, chats.binding = owner, binding
	a.owned.retirement = chats.retirement()
	journal := &chatrepo.Opening{Root: a.journalRoot(), Limits: a.journalLimits()}
	opened, err := owner.Open(ctx, chathandoff.OpenCommand{Mode: repo.StoreMode(a.launch.StoreMode), Binding: binding, PreviousHostDrainConfirmed: a.launch.PreviousHostDrainConfirmed, NewAttempt: envelope.NewID, Journal: journal})
	if err != nil {
		return err
	}
	a.owned.historyOrigin, a.owned.journal = opened.History, journal.Journal
	return nil
}

func (a *storageArea) mutationRoot() mutationrepo.Root {
	return mutationrepo.Root{Path: a.computer.Path, Device: a.computer.Device, Inode: a.computer.Inode, OwnerUID: a.computer.OwnerUID}
}

// stage is the stage owner over the qualified profile; it holds no descriptor
// until a stage runs.
func (a *storageArea) stage() (*stageinfra.Owner, error) {
	return a.stageOwners.Get(func() (*stageinfra.Owner, error) { return stageinfra.New(a.owned.profile) })
}

// operationsLog is the log of this launch's state directory, with the reading
// of process ends over it. A launch without one has a log that refuses every
// call and runs nothing.
func (a *storageArea) operationsLog(lifetime context.Context, ends peer.ProcessEnds) *auditsvc.Lifetime {
	parts := auditsvc.Dependencies{Ends: ends, Clock: accessrepo.Clock{}, Limits: audit.Kept, Generation: a.generation, Gate: &sync.Mutex{},
		Interrupted: func() map[string]time.Time { return a.owned.mutationStore.UnsettledWrites() }}
	_ = a.launch.State(func(directory string) error {
		parts.Repository = auditrepo.New(filepath.Join(directory, "operations"), audit.Kept, time.Now)
		return nil
	})
	return auditsvc.Open(lifetime, auditsvc.LifetimeDependencies{Log: auditsvc.New(parts), Timers: systemclock.System{}, Gate: &sync.Mutex{}})
}

// chatOperations is the one owner of the ledger of one-shot ChatGPT operations,
// over the state directory. It touches nothing until the host asks; a launch
// without a state directory has none, and its calls are refused.
func chatOperations(state func(func(string) error) error, buildID string) (owned *chatoperation.Service, err error) {
	err = state(func(directory string) error {
		records, err := operationrepo.New(directory)
		if err != nil {
			return err
		}
		held, err := chatlease.NewAdmission(directory, buildID)
		if err != nil {
			return err
		}
		owned, err = chatoperation.New(chatoperation.Dependencies{
			Gate: gate.New(), Records: records, Lease: held, Clock: turnclock.System{}, Log: log.Default(),
		})
		return err
	})
	return owned, err
}

// sharedOperation is the ledger's owner as the saved conversation asks it about
// the shared journal.
type sharedOperation struct{ ledger *chatoperation.Service }

func (s sharedOperation) Read(ctx context.Context) (operation.Record, bool, error) {
	read, err := s.ledger.Read(ctx, chatoperation.ReadQuery{})
	if err != nil {
		return operation.Record{}, false, err
	}
	return read.Record, read.Found, nil
}

func (s sharedOperation) Dismiss(ctx context.Context) (string, error) {
	got, err := s.ledger.Dismiss(ctx, chatoperation.DismissCommand{})
	if err != nil {
		return "", err
	}
	return got.Dismissed, nil
}

// savedChat is the one owner of the saved ChatGPT conversation, over the same
// state directory and beside the ledger. It reads nothing until the host asks; a
// launch without a state directory has none, and its calls are refused.
func savedChat(state func(func(string) error) error, ledger *chatoperation.Service) (owned *chatsaved.Service, err error) {
	err = state(func(directory string) error {
		records, err := savedrepo.New(directory)
		if err != nil {
			return err
		}
		owned, err = chatsaved.New(chatsaved.Dependencies{Gate: gate.New(), Records: records, Shared: sharedOperation{ledger}, Clock: turnclock.System{}, Log: log.Default()})
		return err
	})
	return owned, err
}

// openOperations wires the ledger of one-shot ChatGPT operations and, beside it,
// the owners of the saved conversation, of the prepared task, of the manual check
// and of the read-only task. All act when asked.
func (r *owners) openOperations(state func(func(string) error) error, buildID string) (err error) {
	r.operations, err = chatOperations(state, buildID)
	if err != nil {
		return err
	}
	r.savedChat, err = savedChat(state, r.operations)
	if err != nil {
		return err
	}
	r.prepared, err = preparedTask(state, r.operations, r.savedChat)
	if err != nil {
		return err
	}
	r.checks, err = manualCheck(state, r.operations, r.ingress)
	if err != nil {
		return err
	}
	r.reads, err = readOnlyTask(state, r.prepared, r.conversations, r.ingress)
	return err
}

// attemptLedger is the journal of one check, named as the check is.
type attemptLedger struct{ ledger *chatoperation.Service }

func (l attemptLedger) Prepare(ctx context.Context, id string) error {
	_, err := l.ledger.Prepare(ctx, chatoperation.PrepareCommand{Journal: operation.Journal{Attempt: id}, ID: id, Kind: operation.Readonly})
	return err
}

func (l attemptLedger) Intent(ctx context.Context, id string) (bool, error) {
	got, err := l.ledger.Intent(ctx, chatoperation.IntentCommand{Journal: operation.Journal{Attempt: id}, ID: id})
	if err != nil {
		return false, err
	}
	return got.Granted, nil
}

func (l attemptLedger) Retain(ctx context.Context, id string, intended bool, result operation.Result) (operation.Record, error) {
	got, err := l.ledger.Retain(ctx, chatoperation.RetainCommand{Journal: operation.Journal{Attempt: id}, ID: id, Result: result, BeforeDispatch: !intended})
	if err != nil {
		return operation.Record{}, err
	}
	return got.Record, nil
}

// manualCheck is the one owner of the check that the owner of the app starts by
// hand. A launch without a state directory has none, and its calls are refused.
func manualCheck(state func(func(string) error) error, ledger *chatoperation.Service, computer *ComputerIngress) (owned *check.Service, err error) {
	err = state(func(string) error {
		owned, err = check.New(check.Dependencies{Gate: gate.New(), Ledger: attemptLedger{ledger}, Connections: computer.connection()})
		return err
	})
	return owned, err
}

// readTasks is the owner of the prepared task as the read-only operation uses it.
type readTasks struct{ prepared *chattask.Service }

func (t readTasks) Prepare(ctx context.Context, id, shown, workspace string, facts preparedtask.Facts) (time.Time, error) {
	got, err := t.prepared.Prepare(ctx, chattask.PrepareCommand{ID: id, Shown: shown, Kind: operation.Readonly, Workspace: workspace, Facts: facts})
	if err != nil {
		return time.Time{}, err
	}
	return got.Until, nil
}

func (t readTasks) Judge(ctx context.Context, id string, facts preparedtask.Facts) (preparedtask.Verdict, error) {
	got, err := t.prepared.Current(ctx, chattask.CurrentQuery{Kind: operation.Readonly, ID: id, Shown: id, Facts: facts})
	if err != nil {
		return preparedtask.Verdict{}, err
	}
	return got.Verdict, nil
}

func (t readTasks) Forget(ctx context.Context, id string) error {
	_, err := t.prepared.Cancel(ctx, chattask.CancelCommand{ID: id, KeepRecord: true})
	return err
}

// turnSender is the one sender of queued turns as an operation asks it.
type turnSender struct{ sender *dispatch.Service }

func (s turnSender) Send(ctx context.Context, handle string) (bool, error) {
	got, err := s.sender.Send(ctx, dispatch.SendCommand{Handle: handle})
	if err != nil {
		return false, err
	}
	return got.Sent, nil
}
