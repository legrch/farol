package profile

import (
	"context"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

// RetainedQuery names the Tasks whose selections the caller needs, directly or
// by the scopes it holds for them.
type RetainedQuery struct {
	TaskIDs []string
	Scopes  []port.CurrentBinding
}

// RetainedResult is one consistent copy of what the lifetime retains. Its
// handles are the originals, so callers compare them by identity.
type RetainedResult struct {
	Closed        bool
	Tasks, Routes int
	// Clients maps each owned original client to what it was opened for.
	Clients map[port.ProfileClient]string
	// Selected holds only the named Tasks that have a selection.
	Selected map[string]*RetainedTask
	// Read is nil while no selected read has been claimed.
	Read *RetainedRead
}

type RetainedTask struct {
	Owner   port.ProfileOwner
	Client  port.ProfileClient
	Binding task.Binding
	Parent  task.Parent
	Turns   map[port.CurrentBinding]RetainedTurn
}

type RetainedTurn struct {
	Route      port.SelectedJournal
	Parent     port.ProfileParent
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
	out := &RetainedResult{Closed: s.d.Closed.Load(), Tasks: len(s.tasks), Routes: len(s.routes), Clients: make(map[port.ProfileClient]string, len(s.clients)), Selected: make(map[string]*RetainedTask, len(q.TaskIDs)+len(q.Scopes))}
	for client, purpose := range s.clients {
		out.Clients[client] = purpose
	}
	ids := append([]string(nil), q.TaskIDs...)
	for _, scope := range q.Scopes {
		ids = append(ids, scope.TaskID)
	}
	for _, id := range ids {
		record := s.tasks[id]
		if record == nil {
			continue
		}
		turns := make(map[port.CurrentBinding]RetainedTurn, len(record.turns))
		for scope, t := range record.turns {
			turns[scope] = RetainedTurn{Route: t.route, Parent: t.authority.parent, Control: t.control, ChatHandle: t.chatHandle}
		}
		out.Selected[id] = &RetainedTask{Owner: record.owner, Client: record.client, Binding: record.selection.Binding(), Parent: record.parent, Turns: turns}
	}
	if s.read != nil {
		out.Read = &RetainedRead{Selected: s.read.selected, Reader: s.read.reader}
	}
	return out, nil
}
