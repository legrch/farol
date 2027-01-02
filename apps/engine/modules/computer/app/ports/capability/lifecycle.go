package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type LeaveParams struct {
	Member            LaunchMember
	EffectsUnresolved bool
}

// LaunchState is what the markers and the owner of a launch root say at one
// moment. Unconfirmed is a standing Stop that this owner has neither proven nor
// passed by a fresh start. Raised is closed by this owner's next Stop. Another
// owner's Stop is only its marker, so a reader that waits looks again as well.
// The revision and the proof are of the same moment: a Stop is never both
// unconfirmed and proven.
type LaunchState struct {
	Revision connector.StartRevision
	// Proof is the acknowledgement of the newest Stop, nil where there is none:
	// a marker, a restart or an older Stop cannot make one.
	Proof       *ProvenStop
	Stopping    bool
	Unconfirmed bool
	Interrupted bool
	Raised      <-chan struct{}
}

// ProvenStop names the owner's lifetime and the Stop and preparation it proved.
type ProvenStop struct {
	Lifetime    string
	Stop        int
	Preparation int
}

// LaunchMember is one living process of a launch contract, as Join answered it.
// Only the owner that answered it knows what it is.
type LaunchMember interface{}

// LaunchRoot is the owner of one launch root as the membership of a connection
// asks it.
type LaunchRoot interface {
	// Observe reads and changes nothing.
	Observe(context.Context) (LaunchState, error)
	// Join admits one process that serves the prepared contract of that digest.
	Join(ctx context.Context, digest string) (LaunchMember, error)
	// Leave ends a member once; unresolved effects keep its marker as history.
	Leave(context.Context, LeaveParams) error
	// Drop is a member whose connection ended with every call of it returned.
	Drop(ctx context.Context, member LaunchMember) error
}
