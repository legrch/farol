package publication

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Grants reads what the live publication of one host gives the handoff. No grant
// comes from an earlier read: every call visits the publication again.
type Grants struct {
	Publication Client
	HostID      string
	// Scratch opens the private directory the clients of the lifetime work in.
	// It answers the same one on every call.
	Scratch func(context.Context) (repoport.Scratch, error)
	// Verifier makes the check of one sealed authority.
	Verifier func() selectionclient.SelectionVerifier
	Now      func() time.Time
	// See, Create and Control select the methods of this run. The slot separately
	// checks the live participant for the selected workspace.
	See     bool
	Create  bool
	Control bool
	// Retained remembers what was read for the owner's stop. Nil remembers nothing.
	Retained *Retained
}

var _ capabilityport.HandoffGrants = Grants{}

// proven is what a handed off task can be asked under this read. Steering is
// covered by what the grant already requires.
func proven(s selectionclient.AuthoritySnapshot) task.Capabilities {
	stop := s.Interrupt != selectionclient.InterruptQualification{}
	if !s.Selection.FullShell {
		return task.Capabilities{Cancel: stop}
	}
	actions := task.Proven(s.Message != selectionclient.MessageQualification{}, s.Followup != selectionclient.FollowupQualification{}, stop)
	actions.Message = true
	return actions
}
