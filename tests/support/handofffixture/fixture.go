package handofffixture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	accesscap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	effectcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	observationcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	launchclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/launch"
	profileclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/profile"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/id"
)

// Head is the revision of the granted folder.
const Head = "0123456789012345678901234567890123456789"

// Selection is a saved route's choice. Approval tells two approvals of one
// binding apart.
type Selection struct {
	Bound    task.Binding
	Approval string
}

func (s Selection) Binding() task.Binding { return s.Bound }
func (s Selection) Follows() bool         { return true }

// What a test puts another implementation inside of. Every capability is composed
// over these, so it sees the change.
type (
	Records struct {
		capabilityport.ProfileJournal
	}
	Served struct {
		capabilityport.Profile
	}
	Saved struct {
		capabilityport.HandoffGrants
	}
	Agency struct {
		capabilityport.AgentGrants
		capabilityport.AgentWork
		capabilityport.AgentProjects
	}
)

// Engine is one run over a journal that outlives it.
type Engine struct {
	T         *testing.T
	Root      taskrepo.FilesystemRoot
	Store     *taskrepo.Filesystem
	Lifetime  *profilecap.Capability
	Codex     *Codex
	Grant     capabilityport.HandoffGrant
	Published error
	// Reads counts how often the grant was read.
	Reads int
	// counting guards Reads: calls read the grant side by side.
	counting sync.Mutex
	Recheck  error
	Revision string
	// OnHead runs while a create reads the revision, after it found the folder idle.
	OnHead  func()
	Clients []*CodexClient
	// Listed are the projects of the running Codex, nil for the one of the saved
	// route. Listing runs during a look for them, and ListFail answers it.
	Listed   []publication.Candidate
	Listing  func(context.Context)
	ListFail error
	// Lists counts those looks and Executes the grants made for a project.
	Lists    int
	Executes int
	// Granting answers a grant of work on a project, where it is set.
	Granting error
	// origin is that of the lifetime, whatever a test does to the grant.
	origin codex.ProfileOrigin

	Records *Records
	Served  *Served
	Saved   *Saved
	Agency  *Agency
	// Project is the participant's right to the folders.
	Project Admitting
	Access  *accesscap.Capability
	// Observation looks over the saved route, and Effects changes over it.
	Observation *observationcap.Capability
	Effects     *effectcap.Capability
}

// Admitting is a right to the folders that a case writes as a function.
type Admitting func(context.Context, publication.AgentProject) (bool, error)

func (a Admitting) AdmitProject(ctx context.Context, project publication.AgentProject) (bool, error) {
	return a(ctx, project)
}

func (e *Engine) Current(context.Context) (*capabilityport.HandoffGrant, error) {
	e.counting.Lock()
	e.Reads++
	e.counting.Unlock()
	if e.Published != nil {
		return nil, e.Published
	}
	grant := e.Grant
	grant.Authority = Approval{e, grant.Selection, true}
	grant.RecheckJournal = grant.Authority.Recheck
	return &grant, nil
}
func (e *Engine) Head(context.Context, task.Root) (string, error) {
	if e.OnHead != nil {
		e.OnHead()
	}
	return e.Revision, nil
}
func (e *Engine) Now() time.Time { return time.Unix(1000, 0) }
func (e *Engine) Open(input clientport.OpenParams) (clientport.ProfileClient, error) {
	selected, dispatch := input.Selection, input.Dispatch

	c := &CodexClient{
		Codex:    e.Codex,
		binding:  selected.Binding(),
		dispatch: dispatch,
	}
	e.Clients = append(e.Clients, c)
	return c, nil
}

// The agents of these tests hold no Codex. They list the projects of Listed,
// or that of the saved route, and their reading covers the saved route alone.
// Stored work they reach only for a caller that may start a Codex.
func (e *Engine) Journal(_ context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	if e.Published != nil {
		return nil, e.Published
	}
	if !binding.Same(e.Grant.Selection.Binding()) {
		return nil, domain.ErrIdentity
	}
	recheck := func(_ context.Context, asked task.Binding) error {
		if asked != binding {
			return domain.ErrIdentity
		}
		return e.Recheck
	}
	return &capabilityport.HandoffGrant{
		Origin:         e.Grant.Origin,
		Selection:      Selection{Bound: binding},
		Authority:      Proofless{binding},
		RecheckJournal: recheck,
		Sandbox:        "workspace-write",
		ApprovalPolicy: "never",
		ExpiresAt:      e.Grant.ExpiresAt,
		See:            true,
	}, nil
}
func (e *Engine) Stored(_ context.Context, input capabilityport.StoredParams) (publication.Candidate, error) {
	binding, begin := input.Binding, input.Begin

	for _, candidate := range e.projects() {
		if binding.Same(candidate.Binding) {
			if !begin {
				return publication.Candidate{}, domain.ErrUnavailable
			}
			return e.listed(binding), nil
		}
	}
	return publication.Candidate{}, domain.ErrIdentity
}

// Projects lists what the running Codex names.
func (e *Engine) Projects(ctx context.Context) (capabilityport.Projects, error) {
	e.Lists++
	if e.Listing != nil {
		e.Listing(ctx)
	}
	switch {
	case e.Published != nil:
		return capabilityport.Projects{}, e.Published
	case e.ListFail != nil:
		return capabilityport.Projects{}, e.ListFail
	}
	return capabilityport.Projects{Candidates: e.projects()}, nil
}

func (e *Engine) projects() []publication.Candidate {
	if e.Listed != nil {
		return e.Listed
	}
	return []publication.Candidate{e.listed(e.Grant.Selection.Binding())}
}

// listed is the candidate of a binding, over a Codex that proves a start.
func (e *Engine) listed(binding task.Binding) publication.Candidate {
	return Candidate(binding, e.Grant.ComputerGeneration, e.Grant.ExpiresAt)
}

// Candidate is a listed project of the binding.
func Candidate(binding task.Binding, generation uint64, expires time.Time) publication.Candidate {
	proof := codex.Witness{
		BaseSchemaSHA256: "base",
		SchemaSHA256:     "schema",
	}
	return publication.Candidate{
		Binding: binding,
		Program: codex.Probed{
			SchemaSHA256: "schema",
			Handoff:      codex.Witness{SchemaSHA256: "base"},
			Message:      proof,
		},
		ComputerGeneration: generation,
		ExpiresAt:          expires,
	}
}

// Execute grants work on the project: the saved grant over its binding.
func (e *Engine) Execute(_ context.Context, candidate publication.Candidate) (*capabilityport.HandoffGrant, error) {
	e.Executes++
	switch {
	case e.Published != nil:
		return nil, e.Published
	case e.Granting != nil:
		return nil, e.Granting
	}
	grant := e.Grant
	chosen := grant.Selection.(Selection)
	if !candidate.Binding.Same(chosen.Bound) {
		chosen = Selection{
			Bound:    candidate.Binding,
			Approval: "listed",
		}
	}
	grant.Selection, grant.Sandbox, grant.ApprovalPolicy = chosen, "workspace-write", "never"
	grant.Authority = Listing{e, chosen}
	grant.RecheckJournal = grant.Authority.Recheck
	return &grant, nil
}

// Listing is the authority of one grant of work on a listed project.
type Listing struct {
	e        *Engine
	selected Selection
}

func (l Listing) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return l.selected.Bound, nil
}

func (l Listing) Recheck(_ context.Context, binding task.Binding) error {
	saved := l.e.Grant.Selection.(Selection)
	if binding != l.selected.Bound || l.selected.Bound.Same(saved.Bound) && l.selected != saved {
		return domain.ErrIdentity
	}
	if l.e.Published != nil {
		return l.e.Published
	}
	return l.e.Recheck
}

// Approval is the authority of one read of the publication. It holds while that
// is still the one published, and for its exact binding.
type Approval struct {
	e        *Engine
	selected clientport.ProfileSelection
	// routed is the saved route's, which ends with its publication.
	routed bool
}

func (a Approval) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.selected.Binding(), nil
}
func (a Approval) Recheck(_ context.Context, binding task.Binding) error {
	if a.selected != a.e.Grant.Selection || binding != a.selected.Binding() {
		return domain.ErrIdentity
	}
	if a.routed && a.e.Published != nil {
		return a.e.Published
	}
	return a.e.Recheck
}

// Proofless is the authority of a way that asks nothing of the folder.
type Proofless struct {
	Bound task.Binding
}

func (p Proofless) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, domain.ErrUnsupported
}

func (p Proofless) Recheck(_ context.Context, binding task.Binding) error {
	if binding != p.Bound {
		return domain.ErrIdentity
	}
	return nil
}

// Turns is what composition hands the lifetime.
func Turns(t *testing.T) *turncap.Capability {
	t.Helper()
	made, err := turncap.New(providerclient.Client{}, Deadlines())
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// Deadlines is the real budget over the wall clock.
func Deadlines() *budgetcap.Capability { return budgetcap.New(time.Now, systemclock.System{}) }

// Grant is the saved route every run starts with.
func Grant() capabilityport.HandoffGrant {
	root := task.Root{
		Path:               "/fixture/project",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/fixture/project/.git",
	}
	return capabilityport.HandoffGrant{
		Origin: codex.ProfileOrigin{
			ProfileID:         "profile",
			BackendGeneration: "generation",
			OwnerID:           "owner",
		},
		Selection: Selection{Bound: task.Binding{
			Provider:     task.Codex,
			ProfileID:    "profile",
			HostID:       "host",
			ProjectID:    "project",
			WorkspaceID:  "workspace",
			Project:      root,
			Writer:       root,
			ModelAlias:   "alias",
			Model:        "model",
			Effort:       "high",
			ConfigDigest: strings.Repeat("a", 64),
		}},
		Sandbox:        "workspace-write",
		ApprovalPolicy: "on-request",
		ExpiresAt:      time.Unix(2000, 0),
		See:            true,
		Control:        true,
		Capabilities: task.Capabilities{
			Create:   true,
			Continue: true,
			Message:  true,
			Cancel:   true,
		},
	}
}

// Start is the first run over an empty journal.
func Start(t *testing.T) *Engine {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(path, "journal")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		T: t,
		Root: taskrepo.FilesystemRoot{
			ProfileID: "profile",
			Path:      path,
			Device:    uint64(st.Dev),
			Inode:     uint64(st.Ino),
		},
		Codex: NewCodex(),
	}
	return e.Run(Grant())
}

// Run starts a lifetime over the same journal and the same Codex.
func (e *Engine) Run(g capabilityport.HandoffGrant) *Engine {
	e.T.Helper()
	store, err := taskrepo.OpenFilesystem(e.Root)
	if err != nil {
		e.T.Fatal(err)
	}
	next := &Engine{
		T:        e.T,
		Root:     e.Root,
		Store:    store,
		Codex:    e.Codex,
		Grant:    g,
		Revision: Head,
		origin:   g.Origin,
	}
	journal := &admissioncap.Profile{
		Journal:   store,
		Standings: taskrepo.Standings{},
	}
	next.Lifetime, err = profilecap.New(profilecap.Deps{
		OwnerID:           g.Origin.OwnerID,
		ProfileID:         g.Origin.ProfileID,
		BackendGeneration: g.Origin.BackendGeneration,
		Parent:            joined{},
		Journal:           journal,
		Clients:           next,
		Gate:              &sync.Mutex{},
		Closed:            &atomic.Bool{},
		Turns:             Turns(e.T),
		Flags:             profileclient.New(),
	})
	if err != nil {
		e.T.Fatal(err)
	}
	next.Records, next.Served = &Records{journal}, &Served{next.Lifetime}
	next.Saved, next.Agency = &Saved{next}, &Agency{next, next, next}
	next.Project = func(context.Context, publication.AgentProject) (bool, error) { return true, nil }
	if next.Access, err = accesscap.New(accesscap.Deps{
		Origin: g.Origin,
		Work:   next.Agency,
		Agents: next.Agency,
		Clock:  next,
	}); err != nil {
		e.T.Fatal(err)
	}
	next.Observation = next.Observing(next.Saved)
	next.Effects = next.Changing(next.Observation, func() {})
	e.T.Cleanup(next.Stop)
	return next
}

// Observing is the look of this run with another saved route.
func (e *Engine) Observing(route capabilityport.HandoffGrants) *observationcap.Capability {
	e.T.Helper()
	made, err := observationcap.New(observationcap.Deps{
		Origin:   e.origin,
		Journal:  e.Records,
		Lifetime: e.Served,
		Access:   e.Access,
		Grants:   route,
		Clock:    e,
	})
	if err != nil {
		e.T.Fatal(err)
	}
	return made
}

// Changing is the way a change of this run is sent, over another look and told
// of every launch.
func (e *Engine) Changing(looks capabilityport.HandoffObservation, launched func()) *effectcap.Capability {
	e.T.Helper()
	made, err := effectcap.New(effectcap.Deps{
		Origin:      e.origin,
		Journal:     e.Records,
		Lifetime:    e.Served,
		Access:      e.Access,
		Observation: looks,
		Revisions:   e,
		IDs:         id.Random{},
		Clock:       e,
		Budget:      Deadlines(),
		Launches:    launchclient.New(launched),
		Projects:    e.Agency,
	})
	if err != nil {
		e.T.Fatal(err)
	}
	return made
}

// Stop ends the lifetime of the run.
func (e *Engine) Stop() {
	if err := e.Lifetime.Close(context.Background()); err != nil {
		e.T.Error(err)
	}
}

// Restart is the next run under the same grant.
func (e *Engine) Restart() *Engine { e.T.Helper(); e.Stop(); return e.Run(e.Grant) }

// Bytes are the journal as it is on disk.
func (e *Engine) Bytes() []byte {
	e.T.Helper()
	stored, err := os.ReadFile(filepath.Join(e.Root.Path, "journal.json"))
	if err != nil {
		e.T.Fatal(err)
	}
	return bytes.Clone(stored)
}

// Party is the participant of a slot, asking as caller.
func (e *Engine) Party(caller capabilityport.HandoffCaller) capabilityport.HandoffParty {
	by := capabilityport.HandoffParty{
		Client: task.ChatGPT,
		Caller: caller,
		Grants: e.Saved,
	}
	// A nil function in the interface would read as a participant with a right.
	if e.Project != nil {
		by.Project = e.Project
	}
	return by
}

// Within ends a look after its share of a clock that stands still.
func (e *Engine) Within(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, end.Sub(e.Now()))
}

// Allowed is a caller that may always ask.
func Allowed(context.Context) error { return nil }

// TaskID is the one a create of this operation gets. It is written here so that
// a test can name a task before it is created.
func (e *Engine) TaskID(operationID string) string {
	sum := sha256.Sum256([]byte("farol task handoff\x00" + e.Grant.Origin.ProfileID + "\x00" + operationID))
	return "t-" + hex.EncodeToString(sum[:12])
}

// SwitchedOff takes everything from the connector: no right and no route.
func (e *Engine) SwitchedOff() *Engine {
	e.Grant.See, e.Grant.Control, e.Published = false, false, domain.ErrUnavailable
	return e
}

// Renumbered is the same grant after a reboot gave the volume another number.
func Renumbered(g capabilityport.HandoffGrant) capabilityport.HandoffGrant {
	chosen := g.Selection.(Selection)
	chosen.Bound.Project.Device, chosen.Bound.Writer.Device = "9", "9"
	g.Selection = chosen
	return g
}

type joined struct{}

func (joined) Bound() bool {
	return true
}
