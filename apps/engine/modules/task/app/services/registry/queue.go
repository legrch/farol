package registry

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// The gate covers validation, each save and its receipt. A ticket is consumed
// on acceptance, even when the file has to wait.
func (s *Service) report(ctx context.Context, task registry.Ticket, fact registry.Report) (Change, error) {
	id := task.TaskID
	if _, err := fact.Apply(s.state, task); err != nil {
		return Change{}, err
	}
	if err := s.pay(ctx, id); err != nil && err != ErrUnavailable {
		return Change{}, err
	}
	if len(s.debt[id]) == 0 {
		err := s.store(ctx, task, fact)
		if err == nil {
			return changed(s.view(), id), nil
		}
		if err != ErrUnavailable {
			return Change{}, err
		}
		s.steps++
	}
	s.debt[id] = fact.Append(s.debt[id])
	s.schedule()
	result := changed(s.view(), id)
	result.Pending = true
	return result, nil
}

func (s *Service) store(ctx context.Context, task registry.Ticket, fact registry.Report) error {
	next, err := fact.Apply(s.state, task)
	if err != nil {
		return err
	}
	if same(next.Stored(), s.state.Stored()) {
		return nil
	}
	if err = s.write(ctx, next.Stored(), nil); err != nil {
		return err
	}
	s.state = next
	return nil
}

func (s *Service) pay(ctx context.Context, id string) error {
	if s.fenced {
		return ErrUnconfirmed
	}
	if len(s.debt[id]) == 0 {
		return nil
	}
	live, _ := s.state.Task(id)
	for _, fact := range s.debt[id] {
		if err := s.store(ctx, registry.Ticket{TaskID: id, TurnID: live.TurnID}, fact); err != nil {
			return err
		}
		s.debt[id] = s.debt[id][1:]
	}
	s.forget(id)
	return nil
}

func (s *Service) forget(id string) {
	if _, ok := s.debt[id]; ok {
		delete(s.debt, id)
		s.steps++
	}
}

func (s *Service) flush(ctx context.Context) error {
	if s.fenced {
		return ErrUnconfirmed
	}
	for _, task := range s.state.Live() {
		if err := s.pay(ctx, task.ID); err != nil && err != ErrUnavailable {
			return err
		}
	}
	if len(s.debt) > 0 {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) schedule() {
	if s.parts.After == nil || s.timer != nil || s.draining || s.fenced || s.closed || len(s.debt) == 0 {
		return
	}
	s.timer = s.parts.After(time.Second, func() {
		s.parts.Gate.Lock()
		defer s.parts.Gate.Unlock()
		s.timer = nil
		if s.closed || s.draining || s.fenced {
			return
		}
		_ = s.flush(context.Background())
		s.schedule()
	})
}

func (s *Service) stop() {
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
}
