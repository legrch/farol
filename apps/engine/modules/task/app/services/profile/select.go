package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// SelectCommand names one trusted turn. Its Scope is independently selected
// Task identity: it is not derived from Chat's epoch or turn generation. Its
// Parent explicitly names the original external initiating turn.
type SelectCommand struct {
	Turn capability.ProfileTurn
	// Build composes the turn's runtime; nothing is registered unless it succeeds.
	Build capability.ProfileBuild
}

type SelectResult struct{}

// Select creates and retains the Task's original lazy client with its dispatch
// guard from the outset; an external client or later guard rebinding is
// excluded. Selection does not connect, publish admission or start a turn.
func (s *Service) Select(ctx context.Context, c SelectCommand) (*SelectResult, error) {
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
			return s.recheckDispatch(ctx, intent)
		})
		if err != nil {
			return nil, s.d.Classify(err)
		}
		if client == nil || s.clients[client] != "" {
			return nil, s.d.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
		}
		// Until the client is registered below, this call is its only owner. It
		// was never connected, so closing it waits for nothing, and closing it
		// under the gate keeps Close from passing a failure by.
		defer func() {
			if s.clients[client] != "" {
				return
			}
			if failure := client.Close(context.WithoutCancel(ctx)); failure != nil {
				s.unclosed = append(s.unclosed, failure)
			}
		}()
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
	s.clients[record.client] = b.TaskID
	record.turns[b] = turn{route: route, authority: guarded, control: control, chatHandle: in.ChatHandle}
	s.routes = append(s.routes, route)
	return &SelectResult{}, nil
}
