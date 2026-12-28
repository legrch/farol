package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	"github.com/legrch/farol/pkg/envelope"
)

// lose ends the desktop channel. No new updater is made.
func (a *Adapter) lose() { _, _ = a.lifetime.Lose(context.Background(), owner.LoseCommand{}) }

// replied ends the channel when a reply that carried an effect did not reach
// the desktop: the effect was taken and nothing hands it out again.
func (a *Adapter) replied(r envelope.Request, delivered bool) {
	a.mu.Lock()
	_, carried := a.carried[r.RequestID]
	delete(a.carried, r.RequestID)
	a.mu.Unlock()
	if carried && !delivered {
		a.lose()
	}
}
