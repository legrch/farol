package profile

import (
	"context"
	"errors"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Close first withdraws facade authority and fences all retained Task routes,
// then closes each exact owned client and the sole journal. It never cancels a
// provider task, retries unknown cleanup or closes the outer profile owner.
func (c *Capability) Close(ctx context.Context) error {
	if c == nil || ctx == nil || c.closeDone == nil {
		return task.ErrUnavailable
	}
	c.d.Gate.Lock()
	if c.d.Closed.Load() {
		c.d.Gate.Unlock()
		// A retained completed cleanup wins over a later caller cancellation.
		select {
		case <-c.closeDone:
			return c.closed()
		default:
		}
		select {
		case <-c.closeDone:
			return c.closed()
		case <-ctx.Done():
			return task.ErrUnknown
		}
	}
	c.d.Closed.Store(true)
	routes := append([]repo.SelectedJournal(nil), c.routes...)
	clients := make([]clientport.ProfileClient, 0, len(c.clients))
	var retiring []*retirement
	for client, entry := range c.clients {
		if entry.retiring != nil {
			retiring = append(retiring, entry.retiring)
		} else {
			clients = append(clients, client)
		}
	}
	failures := append([]error(nil), c.unclosed...)
	c.d.Gate.Unlock()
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
	if c.d.Journal != nil {
		failures = append(failures, c.d.Journal.Close())
	}
	c.d.Gate.Lock()
	c.closeErr = errors.Join(failures...)
	close(c.closeDone)
	c.d.Gate.Unlock()
	return c.closed()
}

// closed answers every caller with the one retained cleanup outcome.
func (c *Capability) closed() error {
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	return c.closeErr
}
