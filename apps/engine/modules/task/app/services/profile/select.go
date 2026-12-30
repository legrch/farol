package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type SelectCommand struct{}

type SelectResult struct{}

// Select creates and retains the Task's original lazy client with its dispatch
// guard from the outset; an external client or later guard rebinding is
// excluded. Selection does not connect, publish admission or start a turn.
func (c Selection) Select(ctx context.Context, _ SelectCommand) (*SelectResult, error) {
	s := c.Lifetime
	if s == nil {
		return nil, task.ErrUnavailable
	}
	in := c.Turn
	b := in.Scope
	admission := task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	if ctx == nil || ctx.Err() != nil || !admission.Valid() || s.d.Missing(in.Selection) || !in.Selection.Binding().Valid() || in.Selection.Binding().Provider != task.Codex || s.d.Missing(in.Authority) || !task.ID(in.Parent.ThreadID) || !task.ID(in.Parent.TurnID) {
		return nil, s.d.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	if b.OwnerID != s.d.OwnerID || in.Selection.Binding().ProfileID != s.d.ProfileID || !s.d.Bound() {
		return nil, s.d.Refuse("TASK_RUNTIME_IDENTITY_MISMATCH")
	}
	chat, err := s.d.Chats(in.ChatHandle)
	if err != nil {
		return nil, s.d.Refuse("TASK_RUNTIME_IDENTITY_MISMATCH")
	}
	admitted, err := chat.Admission()
	if err != nil {
		return nil, s.d.Refuse("TASK_RUNTIME_AUTHORITY_UNAVAILABLE")
	}
	parent, err := admitted(in.Parent)
	if err != nil {
		return nil, s.d.Classify(err)
	}
	if err = parent.RecheckParent(ctx, in.Parent); err != nil {
		return nil, s.d.Classify(err)
	}
	// Client construction and registration are one critical section, so Close
	// cannot miss a client.
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	// A journal that could not be read records nothing for a new turn. Nothing is
	// released here: earlier turns keep their routes and clients.
	if s.d.Closed.Load() || ctx.Err() != nil || len(s.routes) >= maxRoutes || s.d.Journal != nil && s.d.Journal.Unreadable() {
		return nil, s.d.Refuse("TASK_RUNTIME_UNAVAILABLE")
	}
	record := s.tasks[b.TaskID]
	if record == nil {
		if len(s.tasks) >= maxTasks || s.d.Clients == nil {
			return nil, s.d.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
		}
		owner, err := s.d.Journal.Owner(b.TaskID)
		if err != nil {
			return nil, s.d.Classify(err)
		}
		client, err := s.d.Clients.Open(in.Selection, in.Authority.Recheck, func(ctx context.Context, intent task.Intent) error {
			if intent.TaskID != b.TaskID {
				return task.ErrIdentity
			}
			return s.recheckDispatch(ctx, intent, nil)
		})
		defer s.closeUnregistered(ctx, client)
		if err != nil {
			return nil, s.d.Classify(err)
		}
		if client == nil || s.clients[client].purpose != "" {
			return nil, s.d.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
		}
		record = &owned{owner: owner, selection: in.Selection, parent: in.Parent, client: client, turns: make(map[task.CurrentBinding]turn)}
	} else if record.selection != in.Selection || record.parent != in.Parent {
		return nil, s.d.Refuse("TASK_RUNTIME_IDENTITY_MISMATCH")
	}
	if _, exists := record.turns[b]; exists {
		return nil, s.d.Refuse("TASK_RUNTIME_IDENTITY_MISMATCH")
	}
	route, err := record.owner.Select(b)
	if err != nil {
		return nil, s.d.Classify(err)
	}
	guarded := authority{profile: s, delegate: in.Authority, parent: parent}
	control, err := c.Build(route, record.client, guarded)
	if err != nil {
		return nil, err
	}
	s.tasks[b.TaskID] = record
	s.clients[record.client] = registration{purpose: b.TaskID}
	record.turns[b] = turn{route: route, authority: guarded, control: control, chatHandle: in.ChatHandle}
	s.routes = append(s.routes, route)
	return &SelectResult{}, nil
}

// Selection composes one trusted turn. The builder is inert and runs only
// after the initiating parent has been checked.
type Selection struct {
	Lifetime *Service
	Turn     capability.ProfileTurn
	Build    capability.ProfileBuild
}

// recheckDispatch is the client's immutable hook at its physical write boundary.
// It checks the same durable pending operation, current Task route and actual
// parent after provider waits; reads grant no fresh admission. A task that no
// Chat turn started has the caller of its one operation in place of a parent.
func (s *Service) recheckDispatch(ctx context.Context, intent task.Intent, selectedClient *bound) error {
	if err := s.available(ctx); err != nil {
		return err
	}
	a := intent.Admission
	scope := task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}
	s.d.Gate.Lock()
	record := s.tasks[intent.TaskID]
	if record == nil || record.selection.Binding() != intent.Binding || record.parent != intent.Parent || !a.Valid() || a.TaskID != intent.TaskID || !record.dispatches(intent, selectedClient, scope) {
		s.d.Gate.Unlock()
		return task.ErrIdentity
	}
	selected, ok := record.turns[scope]
	var sent clientport.ProfileFlag
	if record.served != nil && record.served.operation == intent.OperationID {
		sent = record.served.sent
	}
	s.d.Gate.Unlock()
	if !ok {
		return task.ErrIdentity
	}
	operation, err := selected.route.Lookup(ctx, intent.OperationID)
	if err != nil {
		return err
	}
	if operation == nil || operation.Settled || operation.Intent != intent {
		return task.ErrUnknown
	}
	if intent.Action == task.Message || intent.Action == task.Cancel {
		// Steer and stop control the existing running dispatch, never a newly
		// selected turn. A matching pending intent alone cannot refresh its active
		// target. Admitting a stop has already revoked the turn's admission.
		state := task.AdmissionActive
		if intent.Action == task.Cancel {
			state = task.AdmissionRevoked
		}
		snapshot, readErr := selected.route.Read(ctx, intent.TaskID)
		if readErr != nil {
			return readErr
		}
		if snapshot == nil || snapshot.Pending != intent.OperationID || snapshot.Task.ID != intent.TaskID || snapshot.Task.Binding != intent.Binding || snapshot.Task.Parent != intent.Parent || snapshot.Task.Reference != intent.Expected || !intent.Expected.Complete(task.Codex) || snapshot.Task.Lifecycle != task.Running || snapshot.Task.CancelRequested || snapshot.Task.Admission.Binding != a || snapshot.Task.Admission.State != state || (intent.ExactDispatchID != "" && snapshot.Task.DispatchID != intent.ExactDispatchID) {
			return task.ErrState
		}
	}
	if err = selected.authority.Recheck(ctx, intent.Binding); err != nil {
		return err
	}
	if intent.Action != task.Cancel {
		err = selected.route.WithCurrent(ctx, func(current *task.CurrentBinding) error {
			if current == nil || *current != scope {
				return task.ErrState
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	// Complete Task-owner waiting before the final actual Chat parent read.
	// No journal/host work or lifetime gate acquisition follows that read.
	if err = selected.authority.RecheckParent(ctx, intent.Parent); err != nil {
		return err
	}
	if err = s.available(ctx); err != nil {
		return err
	}
	// The parent read may have waited, so the route is asked again, from memory,
	// with nothing left to wait for before the write. The pending intention is
	// already durable: a refusal here leaves the outcome unknown.
	if err = selected.route.Sendable(intent.Action); err != nil {
		return err
	}
	if sent != nil {
		sent.Store(true)
	}
	return nil
}

// dispatches says which actions the record's client may write. A Chat task is
// never stopped here; a handoff writes only the operation it is running. The
// caller holds the gate.
func (o *owned) dispatches(intent task.Intent, selected *bound, scope task.CurrentBinding) bool {
	if o.served == nil && selected != nil {
		return false
	}
	if o.served != nil {
		if selected == nil || selected != o.served.active || selected.scope != scope || o.served.operation != intent.OperationID {
			return false
		}
	}
	switch intent.Action {
	case task.Create, task.Continue, task.Message:
		return true
	case task.Cancel:
		return o.served != nil
	}
	return false
}
