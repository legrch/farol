package container

import (
	"context"
	"sync"
	"sync/atomic"

	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/child"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/profile"
)

// OpenTaskProfile uses only the selected profile's already qualified fixed Task
// child, and opens its clients from the composition that holds the grant's check.
// It never creates a missing profile child or restores active admissions.
// Physical storage qualification/exclusive old-writer handoff are separate gates.
func OpenTaskProfile(qualified *profile.Qualified, peer wire.Context, owner string, chat *ChatIngress, clients *codexclient.ProfileClients) (*TaskProfile, error) {
	journal, err := taskchild.Open(bound(peer, owner, chat), peer.ProfileId, qualified, taskrepo.OpenSelected, taskchild.Refusals{Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure})
	if err != nil {
		return nil, err
	}
	owned := &taskrepo.Profile{Journal: journal, Retire: journal.Close}
	return NewTaskProfile(TaskLifetime(peer, owner, chat, owned, clients, &sync.Mutex{}, &atomic.Bool{}), chat, owned), nil
}

// TaskLifetime joins the profile to the retained turns of this Chat.
func TaskLifetime(peer wire.Context, owner string, chat *ChatIngress, journal *taskrepo.Profile, clients *codexclient.ProfileClients, gate *sync.Mutex, closed *atomic.Bool) *profilesvc.Service {
	chats := parentpeer.Retained(chat)
	return profilesvc.New(profilesvc.Dependencies{OwnerID: owner, ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound:   func() bool { return bound(peer, owner, chat) },
		Journal: journal, Clients: clients, Chats: chats, Gate: gate, Closed: closed,
		Missing: taskchild.Missing, Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure})
}

// bound reports that peer, owner and chat still name one backend.
func bound(peer wire.Context, owner string, chat *ChatIngress) bool {
	return profilesvc.Bound(peer, owner, chat, profilesvc.Judges[wire.Context]{Owner: envelope.ValidID, Missing: taskchild.Missing,
		Peer: func(peer wire.Context) error { return envelope.ValidateValue("Context", peer) }})
}

// NewTaskProfile serves one lifetime with the Chat and the journal it was built
// over.
func NewTaskProfile(lifetime *profilesvc.Service, chat *ChatIngress, journal *taskrepo.Profile) *TaskProfile {
	return &TaskProfile{lifetime: lifetime, chat: chat, journal: journal}
}

// SelectCodex composes the selected turn's facade inside Task's selection. A
// turn is trusted Root selection, never a renderer or wire body.
func (p *TaskProfile) SelectCodex(ctx context.Context, turn capability.ProfileTurn) (*delegation.Ingress, error) {
	return delegation.Select(ctx, p != nil, p.service(), turn, func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (*delegation.Ingress, error) {
		selected := parentpeer.ForTurn(turn, route, client)
		return NewTaskIngress(delegation.Inputs{Route: selected.Route, Binding: selected.Binding, Authority: authority, Delivery: turn.Delivery, Codex: selected.Codex}, selected.Parent)
	})
}

func (p *TaskProfile) service() *profilesvc.Service {
	return profilesvc.Held(p, func(p *TaskProfile) *profilesvc.Service { return p.lifetime })
}

// Available lets the delegation surface refuse a closed profile.
func (p *TaskProfile) Available(ctx context.Context) error {
	_, err := p.service().Available(ctx, profilesvc.AvailableQuery{})
	return err
}

// Close retires the Task lifetime; the outer profile owner stays open.
func (p *TaskProfile) Close(ctx context.Context) error {
	return profilesvc.Retire(ctx, p != nil, p.service())
}

// taskPublication is Task's view of a root's publication; a missing root has
// none.
func taskPublication(published *publicationct.Contract) publicationpeer.Publication {
	return publicationpeer.New(published, envelope.ValidID)
}

// PublishedCodexTurn names the publication a Task turn is selected over. Its
// origin is read from the publication, never supplied; the lifetime that receives
// the command compares it with its own. No production code selects a turn yet.
func (p *TaskProfile) PublishedCodexTurn(current *publicationct.Contract, turn codexclient.PublishedTurn) profilesvc.PublishedCommand {
	origin, source := taskPublication(current).Published(turn)
	return profilesvc.PublishedCommand{Origin: origin, Source: source}
}

// claimRead names the publication the lifetime's one read is claimed over.
func (p *TaskProfile) claimRead(current *publicationct.Contract, read codexclient.ProfileRead) profilesvc.ClaimCommand {
	origin, source := taskPublication(current).Claim(read)
	return profilesvc.ClaimCommand{Origin: origin, Source: source}
}

// NewTaskReads joins the selected read to the lifetime open returns and to this
// publication, over the scratch of each selection.
func NewTaskReads(current *publicationct.Contract, read codexclient.ProfileRead, open func() (*TaskProfile, error)) *profilesvc.Reads {
	return &profilesvc.Reads{Published: current != nil, Port: codexclient.ClaimedPort,
		Open: func() (*profilesvc.Service, func(store.SelectedScratch) profilesvc.ClaimCommand, error) {
			p, err := open()
			return p.service(), func(root store.SelectedScratch) profilesvc.ClaimCommand { return p.claimRead(current, read.Over(root)) }, err
		}}
}
