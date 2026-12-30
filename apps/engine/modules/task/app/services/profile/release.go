package profile

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A registration stays with the client until its cleanup succeeds. Close
// joins an in-flight retirement and reports its one outcome.
type registration struct {
	purpose   string
	retiring  *retirement
	borrowers int
}

type retirement struct {
	done chan struct{}
	err  error
}

func (s *Service) release(ctx context.Context, client clientport.ProfileClient) error {
	if client == nil {
		return nil
	}
	s.d.Gate.Lock()
	entry, registered := s.clients[client]
	if !registered {
		s.d.Gate.Unlock()
		return nil
	}
	if end := entry.retiring; end != nil {
		s.d.Gate.Unlock()
		<-end.done
		return end.err
	}
	if s.d.Closed.Load() || entry.borrowers != 0 {
		s.d.Gate.Unlock()
		return task.ErrUnavailable
	}
	end := &retirement{done: make(chan struct{})}
	entry.retiring = end
	s.clients[client] = entry
	s.d.Gate.Unlock()

	end.err = client.Close(ctx)
	s.d.Gate.Lock()
	if end.err == nil {
		delete(s.clients, client)
	}
	close(end.done)
	s.d.Gate.Unlock()
	return end.err
}

// Only inert clients can be unregistered. Close them under the gate so the
// lifetime cannot finish before their cleanup, even on a failed Open.
func (s *Service) closeUnregistered(ctx context.Context, client clientport.ProfileClient) {
	if client == nil || s.clients[client].purpose != "" {
		return
	}
	if err := client.Close(context.WithoutCancel(ctx)); err != nil {
		s.unclosed = append(s.unclosed, err)
	}
}
