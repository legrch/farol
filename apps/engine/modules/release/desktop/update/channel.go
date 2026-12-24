package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	"github.com/legrch/farol/transport/desktop"
)

// lose ends the desktop channel, once: the service answers every outstanding
// effect, and no further open is admitted. No new service is made.
func (a *Adapter) lose() {
	a.mu.Lock()
	service, again := a.service, a.lost
	a.lost = true
	a.mu.Unlock()
	if again || service == nil {
		return
	}
	_, _ = service.Lose(context.Background(), owner.LoseCommand{})
}

// replied ends the channel when a reply that carried an effect did not reach
// the desktop: the effect was taken and nothing hands it out again.
func (a *Adapter) replied(r desktop.Request, delivered bool) {
	a.mu.Lock()
	_, carried := a.carried[r.RequestID]
	delete(a.carried, r.RequestID)
	a.mu.Unlock()
	if carried && !delivered {
		a.lose()
	}
}
