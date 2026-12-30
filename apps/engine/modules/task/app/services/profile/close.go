package profile

import (
	"context"
	"errors"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CloseCommand struct{}

type CloseResult struct{}

// Close first withdraws facade authority and fences all retained Task routes,
// then closes each exact owned client and the sole journal. It never cancels a
// provider task, retries unknown cleanup or closes the outer profile owner.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	if s == nil || ctx == nil || s.closeDone == nil {
		return nil, task.ErrUnavailable
	}
	s.d.Gate.Lock()
	if s.d.Closed.Load() {
		s.d.Gate.Unlock()
		// A retained completed cleanup wins over a later caller cancellation.
		select {
		case <-s.closeDone:
			return s.closed()
		default:
		}
		select {
		case <-s.closeDone:
			return s.closed()
		case <-ctx.Done():
			return nil, task.ErrUnknown
		}
	}
	s.d.Closed.Store(true)
	routes := append([]repo.SelectedJournal(nil), s.routes...)
	clients := make([]clientport.ProfileClient, 0, len(s.clients))
	var retiring []*retirement
	for client, entry := range s.clients {
		if entry.retiring != nil {
			retiring = append(retiring, entry.retiring)
		} else {
			clients = append(clients, client)
		}
	}
	failures := append([]error(nil), s.unclosed...)
	s.d.Gate.Unlock()
	for _, route := range routes {
		route.Fence()
	}
	for _, client := range clients {
		failures = append(failures, client.Close(ctx))
	}
	for _, end := range retiring {
		<-end.done
		failures = append(failures, end.err)
	}
	if s.d.Journal != nil {
		failures = append(failures, s.d.Journal.Close())
	}
	s.d.Gate.Lock()
	s.closeErr = errors.Join(failures...)
	close(s.closeDone)
	s.d.Gate.Unlock()
	return s.closed()
}

// closed answers every caller with the one retained cleanup outcome.
func (s *Service) closed() (*CloseResult, error) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if s.closeErr != nil {
		return nil, s.closeErr
	}
	return &CloseResult{}, nil
}

// Retire closes a lifetime. An absent one has nothing to retire.
func Retire(ctx context.Context, present bool, lifetime *Service) error {
	if !present {
		return nil
	}
	_, err := lifetime.Close(ctx, CloseCommand{})
	return err
}
