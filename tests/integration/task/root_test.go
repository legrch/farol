// Package task_test holds what Task, Chat and Computer do together, over
// scripted journals, stores, browsers and providers.
//
// The owners are bound by the functions that apps/engine/boot/container binds the
// product's with. This file only holds what the storage of one profile holds in
// the product, so that a test can replace a double or take a lock.
package task_test

import (
	"cmp"
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	computercapabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	computerpublicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	taskcapabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	taskclientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	profileclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/profile"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	taskpublicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
)

// ComputerIngress is one Computer root over the Store, files and clock a test
// gives it: the publication, the read intents and the claim set.
type ComputerIngress struct {
	effects            sync.Mutex
	approvalProjection sync.RWMutex
	mu                 sync.Mutex
	guard              struct {
		mu sync.Mutex
	}

	root       *publicationcap.Capability
	published  *computerpublicationpeer.Server
	intents    *intentsvc.Service
	operations *claimcap.Capability
	asked      *admissionRecorder
	claimLog   claimLog
	route      *executioncap.Holder
	typed      workspacerpc.Typed

	store             accessrepo.Held
	native            computerclientport.Files
	clock             clock.Clock
	approvals         peerport.IntentClock
	peer              wire.Context
	ownerID           string
	computerID        string
	taskCurrentSource taskpublicationpeer.Resolver
}

// withClaims gives a literal root its services over its own gates.
func withClaims(root *ComputerIngress) *ComputerIngress {
	if err := root.publishOver(root.shared()); err != nil {
		panic(err)
	}
	var err error
	root.typed, err = container.TypedCalls()
	if err != nil {
		panic(err)
	}
	root.intents, root.route, err = container.ComputerIntents(root.shared(), root.root, root)
	if err != nil {
		panic(err)
	}
	return root
}

// shared is this root as its owners share it.
func (s *ComputerIngress) shared() accessrepo.Root {
	return accessrepo.Root{
		Effects:    &s.effects,
		Fence:      &s.guard.mu,
		State:      &s.mu,
		Projection: &s.approvalProjection,
		Store:      func() accessrepo.Held { return s.store },
		Native:     func() computerclientport.Files { return s.native },
		Clock:      s.publicationClock,
		Approvals:  s.approvalClock,
		Identity:   s.publicationIdentity,
		Claim:      s.claim,
	}
}

// publishOver gives the root its publication service over held.
func (s *ComputerIngress) publishOver(held accessrepo.Root) (err error) {
	s.root, s.operations, err = container.ComputerPublication(held)
	s.published = computerpublicationpeer.New(s.root)
	return err
}

// claim is the claim function composition hands to the root's owners; it keeps
// what it claimed.
func (s *ComputerIngress) claim(operation string) error {
	err := s.operations.Claim(context.Background(), operation)
	if err == nil {
		s.claimLog.add(operation)
	}
	return err
}

func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{
		ProfileID:         s.peer.ProfileId,
		BackendGeneration: s.peer.BackendGeneration,
		OwnerID:           s.ownerID,
		ComputerID:        s.computerID,
	}
}

func (s *ComputerIngress) publicationClock() clock.Clock {
	return cmp.Or(s.clock, clock.Clock(accessrepo.Clock{}))
}

// approvalClock is the clock of the account approvals, the system's when none
// was selected.
func (s *ComputerIngress) approvalClock() peerport.IntentClock {
	return cmp.Or(s.approvals, peerport.IntentClock(systemclock.System{}))
}

func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	return s.root.Freeze(ctx)
}

func (s *ComputerIngress) Methods() map[string]envelope.Method {
	service := workspacesvc.New(workspacesvc.Deps{
		Clock: accessrepo.Clock{},
		Route: s.route,
	})
	return container.ComputerMethods(s.shared(), service, s.typed)
}

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (string, error) {
	fence, err := s.root.Deactivate(ctx, operation)
	if err != nil {
		return "", err
	}
	return strconv.FormatUint(fence, 10), nil
}

// publishing is one publication of these tests, in the engine's own values.
type publishing struct {
	Fence            string
	SettingsRevision string
	Approval         authority.Approval
	Facts            *peerport.DocumentFacts
	Renewable        bool
}

// Publish publishes an approval at this root, with what Task derives from its
// facts, and answers with the receipt a window is shown.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in publishing) (*wire.ComputerAuthorityPublication, error) {
	prepare := func(ctx context.Context) (*publication.Prepared, error) {
		carried, err := container.TaskCarrier(s.peer.ProfileId, s.taskCurrentSource).Carry(ctx, peerport.CarryParams{
			Facts:    in.Facts,
			Approval: in.Approval,
		})
		if err != nil {
			return nil, err
		}
		return &publication.Prepared{
			Approval:         in.Approval,
			Task:             carried,
			Fence:            in.Fence,
			SettingsRevision: in.SettingsRevision,
			Renewable:        in.Renewable,
		}, nil
	}
	out, err := s.root.Publish(ctx, computercapabilityport.DocumentPublishParams{
		Operation: operation,
		Prepare:   prepare,
	})
	if err != nil {
		return nil, err
	}
	receipt := mapping.PublicationToWire(out)
	return &receipt, nil
}

// contract is this root's publication as Task reads it; no root has none.
func (s *ComputerIngress) contract() *computerpublicationpeer.Server {
	if s == nil {
		return nil
	}
	return s.published
}

// shareChat gives the read intents of computer the Chat host, as a start does.
func shareChat(chat *container.ChatIngress, computer *ComputerIngress) error {
	return container.ShareChat(chat, computer.shared(), computer.intents)
}

// TaskProfile is the product's profile beside the journal, clients and lifetime
// that a test gave it.
type TaskProfile struct {
	taskcapabilityport.Profile
	gate    sync.Mutex
	closed  atomic.Bool
	peer    wire.Context
	owner   string
	chat    *container.ChatIngress
	journal *admissioncap.Profile
	// admissions is what journal is over, which a case may replace.
	admissions *closedJournal
	clients    *codexclient.ProfileClients
	owners     map[string]taskcapabilityport.ProfileOwner
	routes     map[task.CurrentBinding]*admissioncap.Route
	original   taskclientport.ProfileClient
	// opened counts the clients that the lifetime asked for.
	opened int
	// build composes each turn over a client, so that a test can wrap either.
	build handoffBuild
}

// Observe the fixture's own factories without exposing handles through inspection.
type observedJournal struct {
	taskcapabilityport.ProfileJournal
	profile *TaskProfile
}

func (j observedJournal) Owner(id string) (taskcapabilityport.ProfileOwner, error) {
	owner, err := j.ProfileJournal.Owner(id)
	if err != nil {
		return nil, err
	}
	j.profile.owners[id] = owner
	return observedOwner{owner, j.profile}, nil
}

type observedOwner struct {
	taskcapabilityport.ProfileOwner
	profile *TaskProfile
}

func (o observedOwner) Select(scope task.CurrentBinding) (taskcapabilityport.SelectedJournal, error) {
	route, err := o.ProfileOwner.Select(scope)
	if err == nil {
		o.profile.routes[scope], _ = route.(*admissioncap.Route)
	}
	return route, err
}

type observedClients struct {
	profile *TaskProfile
}

func (o observedClients) Open(input taskclientport.OpenParams) (taskclientport.ProfileClient, error) {
	client, err := o.profile.clients.Open(input)
	o.profile.original = client
	o.profile.opened++
	return client, err
}

// closedJournal is a journal whose rows and whose end a case answers apart.
type closedJournal struct {
	repoport.AdmissionJournal
	close func() error
}

func (j *closedJournal) Close() error { return j.close() }

func newTaskProfile(peer wire.Context, owner string, chat *container.ChatIngress, journal repoport.AdmissionJournal, closeJournal func() error, clients *codexclient.ProfileClients) *TaskProfile {
	admissions := &closedJournal{
		AdmissionJournal: journal,
		close:            closeJournal,
	}
	p := &TaskProfile{
		peer:  peer,
		owner: owner,
		chat:  chat,
		journal: &admissioncap.Profile{
			Journal:   admissions,
			Standings: taskrepo.Standings{},
		},
		admissions: admissions,
		clients:    clients,
	}
	p.owners = make(map[string]taskcapabilityport.ProfileOwner)
	p.routes = make(map[task.CurrentBinding]*admissioncap.Route)
	turns, err := turncap.New(providerclient.Client{}, budgetcap.New(time.Now, systemclock.System{}))
	if err != nil {
		panic(err)
	}
	p.build = turns.Build
	p.Profile, err = profilecap.New(profilecap.Deps{
		OwnerID:           owner,
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		Parent:            parentpeer.New(peer, owner, chat, envelope.ValidateValue, envelope.ValidID),
		Journal:           observedJournal{p.journal, p},
		Clients:           observedClients{p},
		Gate:              &p.gate,
		Closed:            &p.closed,
		Turns: handoffBuild(func(input taskcapabilityport.BuildParams) (taskcapabilityport.HandoffTurn, error) {
			return p.build(input)
		}),
		Flags: profileclient.New(),
	})
	if err != nil {
		panic(err)
	}
	return p
}

// ownChatHost is the Chat host of this root's own profile, backend and owner.
func (s *ComputerIngress) ownChatHost() intentsvc.ChatHost {
	id := s.publicationIdentity()
	return intentsvc.ChatHost{
		ProfileID:         id.ProfileID,
		BackendGeneration: id.BackendGeneration,
		Owner:             id.OwnerID,
	}
}

func (s *ComputerIngress) AdmitOperation(id string) (bool, error) {
	if s.asked != nil {
		return s.asked.AdmitOperation(id)
	}
	return s.operations.AdmitOperation(id)
}
func (s *ComputerIngress) Unknown() bool {
	return s.revoked()
}
func (s *ComputerIngress) AdmissionBarred() bool {
	return s.root.AdmissionBarred()
}
