package boot

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/app/services/workflow"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	parentpeer "github.com/legrch/farol/modules/task/infra/peer/parent"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	workflowrt "github.com/legrch/farol/modules/task/infra/workflow"
	"github.com/legrch/farol/transport/desktop"
)

// TaskProfile joins one backend's trusted values to Task's profile lifetime,
// which owns the journal owners, the original clients, the dispatch recheck and
// close. NativeRuntime must not expose it until trusted selection is connected.
type TaskProfile struct {
	lifetime *profile.Service
	gate     sync.Mutex
	closed   atomic.Bool
	peer     wire.Context
	owner    string
	chat     *ChatIngress
	journal  *taskrepo.Profile
	clients  *codexclient.ProfileClients
}

// OpenTaskProfile uses only the selected profile's already qualified fixed Task
// child. It never creates a missing profile child or restores active admissions.
// Physical storage qualification/exclusive old-writer handoff are separate gates.
func OpenTaskProfile(qualified *QualifiedProfile, peer wire.Context, owner string, chat *ChatIngress) (*TaskProfile, error) {
	if qualified == nil || !taskProfileIdentity(peer, owner, chat) {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_INPUT_INVALID")
	}
	root, err := qualified.TaskRoot()
	if err != nil || root.ProfileID != peer.ProfileId {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	journal, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{ProfileID: root.ProfileID, Path: root.Path, Device: root.Device, Inode: root.Inode})
	if err != nil {
		return nil, taskRuntimeError(err)
	}
	current, err := qualified.TaskRoot()
	if err != nil || current != root {
		return nil, errors.Join(taskRuntimeUnavailable("TASK_RUNTIME_OWNER_UNAVAILABLE"), journal.Close())
	}
	return newTaskProfile(peer, owner, chat, journal, journal.Close), nil
}

func taskProfileIdentity(peer wire.Context, owner string, chat *ChatIngress) bool {
	return desktop.ValidateValue("Context", peer) == nil && desktop.ValidID(owner) && chat != nil && chat.Peer() == peer && chat.Owner() == owner
}

// Private seam only for labelled CPU journal boundaries. The public constructor
// always opens the qualified native repository above, once for the profile.
func newTaskProfile(peer wire.Context, owner string, chat *ChatIngress, journal port.AdmissionJournal, closeJournal func() error) *TaskProfile {
	p := &TaskProfile{peer: peer, owner: owner, chat: chat, journal: &taskrepo.Profile{Journal: journal, Retire: closeJournal}, clients: codexclient.NativeProfileClients()}
	chats := parentpeer.Chats(func(handle string) (parentpeer.Turn, error) {
		h, err := p.chat.Get(handle)
		if err != nil {
			return parentpeer.Turn{}, err
		}
		return parentpeer.Turn{Binding: h.Binding, Admission: h.Conversation.Admission}, nil
	})
	p.lifetime = profile.New(profile.Dependencies{OwnerID: owner, ProfileID: peer.ProfileId,
		Bound:   func() bool { return taskProfileIdentity(p.peer, p.owner, p.chat) },
		Journal: p.journal, Clients: p.clients, Chats: chats, Gate: &p.gate, Closed: &p.closed,
		Missing: delegation.Missing, Refuse: taskRuntimeUnavailable, Classify: taskRuntimeError})
	return p
}

// CodexTaskTurn is trusted Root selection, never a renderer/wire body.
type CodexTaskTurn struct {
	Scope      port.CurrentBinding
	Selection  codexclient.Selection
	Followup   codexclient.FollowupQualification
	Authority  port.Authority
	Delivery   port.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

// SelectCodex composes the selected turn's facade inside Task's selection.
func (p *TaskProfile) SelectCodex(ctx context.Context, input CodexTaskTurn) (*delegation.Ingress, error) {
	if p == nil {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_INPUT_INVALID")
	}
	var ingress *delegation.Ingress
	_, err := p.lifetime.Select(ctx, profile.SelectCommand{
		Turn: port.ProfileTurn{Scope: input.Scope, Selection: codexclient.ProfileSelection{Selection: input.Selection, Followup: input.Followup},
			Authority: input.Authority, Delivery: input.Delivery, Parent: task.Parent(input.Parent), ChatHandle: input.ChatHandle},
		Build: func(route port.SelectedJournal, client port.ProfileClient, authority port.Authority) (any, error) {
			built, err := NewTaskIngress(TaskRuntimeInputs{Route: taskrepo.ProfileRoute(route), Binding: input.Selection.Binding, Authority: authority, Delivery: input.Delivery, Codex: codexclient.ProfileClient(client)}, input.Parent)
			if err != nil {
				return nil, err
			}
			ingress = built
			return built.Control(), nil
		},
	})
	if err != nil {
		return nil, err
	}
	return ingress, nil
}

func (p *TaskProfile) service() *profile.Service {
	if p == nil {
		return nil
	}
	return p.lifetime
}

// Available lets the delegation surface refuse a closed profile.
func (p *TaskProfile) Available(ctx context.Context) error {
	_, err := p.service().Available(ctx, profile.AvailableQuery{})
	return err
}

// Close retires the Task lifetime; the outer profile owner stays open.
func (p *TaskProfile) Close(ctx context.Context) error {
	if p == nil {
		return nil
	}
	_, err := p.lifetime.Close(ctx, profile.CloseCommand{})
	return err
}

// NewWorkflow captures a workflow over turns this profile already selected. No
// production code calls it, and NativeRuntime neither exposes nor activates it.
func (p *TaskProfile) NewWorkflow(ctx context.Context, in profile.CaptureCommand) (*profile.Workflow, error) {
	return profile.CaptureWorkflow(ctx, p.service(), profile.WorkflowDependencies{
		Chats: parentpeer.Entries(func(handle string) (parentpeer.Entry, error) {
			h, err := p.chat.Get(handle)
			return parentpeer.Entry{ID: h.ID, Binding: h.Binding, Conversation: h.Conversation}, err
		}),
		Stores:   func() (port.WorkflowStore, bool) { return workflowrt.Held(p.journal) },
		Controls: workflowrt.Controls{},
		Runners:  workflowrt.Runners(workflow.NewEngine),
	}, in)
}
