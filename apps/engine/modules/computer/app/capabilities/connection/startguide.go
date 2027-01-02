package connection

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// StartGuide gives back only a connection that the folder change took away, and
// only under the owner's count of Disconnects at which it began.
func (s *Capability) StartGuide(ctx context.Context, ownerStops uint64) capabilityport.GuideOutcome {
	return guideAnswer(s.Start(ctx, StartCommand{
		Resume:     true,
		ownerStops: &ownerStops,
	}))
}
