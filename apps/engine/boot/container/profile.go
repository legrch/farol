package container

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
)

// OpenProfile composes the lifetime of the selected profile's already qualified
// fixed Task child, and opens its clients from the composition that holds the
// grant's check. It never creates a missing profile child or restores active
// admissions. Physical storage qualification/exclusive old-writer handoff are
// separate gates.
func OpenProfile(qualified *profile.Qualified, peer wire.Context, owner string, chat *ChatIngress, clients *codexclient.ProfileClients) (capability.Profile, error) {
	journal, err := taskchild.Open(parentpeer.Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID), peer.ProfileId, qualified, taskrepo.OpenSelected)
	if err != nil {
		return nil, err
	}
	turns, err := turn.New(intent.Fingerprint, progress.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		return nil, errors.Join(err, journal.Close())
	}
	opened, err := profilecap.New(profilecap.Dependencies{OwnerID: owner, ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound:   func() bool { return parentpeer.Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID) },
		Journal: &taskrepo.Profile{Journal: journal, Retire: journal.Close}, Clients: clients, Turns: turns,
		Gate: &sync.Mutex{}, Closed: &atomic.Bool{},
		NewFlag: func() clientport.ProfileFlag { return &atomic.Bool{} },
		Missing: taskchild.Missing})
	if err != nil {
		return nil, errors.Join(err, journal.Close())
	}
	return opened, nil
}

// taskPublication is Task's view of a root's publication; a missing root has
// none.
func taskPublication(published *publicationct.Contract) publicationpeer.Publication {
	return publicationpeer.New(published, envelope.ValidID)
}
