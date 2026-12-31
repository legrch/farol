package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type RetainedQuery struct {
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
	out := &RetainedResult{Closed: s.d.Closed.Load(), Tasks: len(s.tasks), Routes: len(s.routes)}
	if q.Clients {
		out.Clients = make([]string, 0, len(s.clients))
		for _, entry := range s.clients {
			out.Clients = append(out.Clients, entry.purpose)
		}
	}
	if s.read != nil {
		out.Read = &RetainedRead{Ready: s.read.reader != nil}
	}
	return out, nil
}

type RetainedRead struct{ Ready bool }
