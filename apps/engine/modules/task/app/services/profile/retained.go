package profile

import (
	"context"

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
	// Clients includes the purpose of each registered client.
	Clients bool
}

// RetainedResult contains facts only. No handle can escape through inspection.
type RetainedResult struct {
	Closed bool
	// Tasks and Routes count what is retained. No production code reads them;
	// tests, composition's included, are the only readers.
	Tasks, Routes int
	Clients       []string
	// Selected holds only the named Tasks that have a selection.
	Selected map[string]*RetainedTask
	// Read is nil while no selected read has been claimed.
	Read *RetainedRead
}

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
		out.Clients = make([]string, 0, len(s.clients))
		for _, entry := range s.clients {
			out.Clients = append(out.Clients, entry.purpose)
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
			copied.Turns[scope] = t.chatHandle
		}
	}
	if s.read != nil {
		out.Read = &RetainedRead{Ready: s.read.reader != nil}
	}
	return out, nil
}

type RetainedTask struct {
	Binding task.Binding
	Parent  task.Parent
	Turns   map[task.CurrentBinding]string
}

type RetainedRead struct{ Ready bool }

// copyTask adds one Task's association to the copy, with all its turns when
// asked. The caller holds the gate.
func (s *Service) copyTask(out map[string]*RetainedTask, id string, every bool) *RetainedTask {
	record := s.tasks[id]
	if record == nil {
		return nil
	}
	copied := out[id]
	if copied == nil {
		copied = &RetainedTask{Binding: record.selection.Binding(), Parent: record.parent, Turns: make(map[task.CurrentBinding]string)}
		out[id] = copied
	}
	if every {
		for scope, t := range record.turns {
			copied.Turns[scope] = t.chatHandle
		}
	}
	return copied
}
