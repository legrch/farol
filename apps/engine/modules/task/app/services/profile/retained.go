package profile

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// RetainedQuery names what the caller needs copied: Tasks directly, or the turns
// it holds scopes for.
type RetainedQuery struct {
	// TaskIDs copies every turn of each named Task.
	TaskIDs []string
	// Scopes copies the named turns and no other turn of their Tasks.
	Scopes []task.CurrentBinding
	// Siblings widens Scopes to every turn of the Tasks they name.
	Siblings bool
	// Clients copies the owned clients, which no other field selects.
	Clients bool
}

// RetainedResult is one consistent copy of what the lifetime retains. Its
// handles are the originals, so callers compare them by identity.
type RetainedResult struct {
	Closed bool
	// Tasks and Routes count what is retained. No production code reads them;
	// tests, composition's included, are the only readers.
	Tasks, Routes int
	// Clients maps each owned original client to what it was opened for. It is
	// nil unless the query asked.
	Clients map[clientport.ProfileClient]string
	// Selected holds only the named Tasks that have a selection.
	Selected map[string]*RetainedTask
	// Read is nil while no selected read has been claimed.
	Read *RetainedRead
}

type RetainedTask struct {
	Owner   repo.ProfileOwner
	Client  clientport.ProfileClient
	Binding task.Binding
	Parent  task.Parent
	Turns   map[task.CurrentBinding]RetainedTurn
}

type RetainedTurn struct {
	Route      repo.SelectedJournal
	Parent     peer.ProfileParent
	Control    any
	ChatHandle string
}

type RetainedRead struct{ Selected, Reader any }

// Retained is observation only: it admits nothing and answers after Close and
// after the caller's cancellation too.
func (s *Service) Retained(_ context.Context, q RetainedQuery) (*RetainedResult, error) {
	if s == nil {
		return nil, task.ErrUnavailable
	}
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	out := &RetainedResult{Closed: s.d.Closed.Load(), Tasks: len(s.tasks), Routes: len(s.routes), Selected: make(map[string]*RetainedTask, len(q.TaskIDs)+len(q.Scopes))}
	if q.Clients {
		out.Clients = make(map[clientport.ProfileClient]string, len(s.clients))
		for client, purpose := range s.clients {
			out.Clients[client] = purpose
		}
	}
	for _, id := range q.TaskIDs {
		s.copyTask(out.Selected, id, true)
	}
	for _, scope := range q.Scopes {
		copied := s.copyTask(out.Selected, scope.TaskID, q.Siblings)
		if copied == nil {
			continue
		}
		if t, ok := s.tasks[scope.TaskID].turns[scope]; ok {
			copied.Turns[scope] = t.retained()
		}
	}
	if s.read != nil {
		out.Read = &RetainedRead{Selected: s.read.selected, Reader: s.read.reader}
	}
	return out, nil
}

// copyTask adds one Task's association to the copy, with all its turns when
// asked. The caller holds the gate.
func (s *Service) copyTask(out map[string]*RetainedTask, id string, every bool) *RetainedTask {
	record := s.tasks[id]
	if record == nil {
		return nil
	}
	copied := out[id]
	if copied == nil {
		copied = &RetainedTask{Owner: record.owner, Client: record.client, Binding: record.selection.Binding(), Parent: record.parent, Turns: make(map[task.CurrentBinding]RetainedTurn)}
		out[id] = copied
	}
	if every {
		for scope, t := range record.turns {
			copied.Turns[scope] = t.retained()
		}
	}
	return copied
}

func (t turn) retained() RetainedTurn {
	return RetainedTurn{Route: t.route, Parent: t.authority.parent, Control: t.control, ChatHandle: t.chatHandle}
}

// route finds the journal of one exactly selected turn, or nil. The gate covers
// the two map lookups only and nothing is copied.
func (s *Service) route(scope task.CurrentBinding) repo.SelectedJournal {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record := s.tasks[scope.TaskID]
	if record == nil {
		return nil
	}
	return record.turns[scope].route
}
