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

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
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
	Records struct{ repo.ProfileJournal }
	Served  struct{ capability.HandoffLifetime }
	Saved   struct{ capability.HandoffGrants }
	Agency  struct {
		capability.AgentGrants
		capability.AgentWork
	}
)

// Engine is one run over a journal that outlives it.
type Engine struct {
	T         *testing.T
	Root      taskrepo.FilesystemRoot
	Store     *taskrepo.Filesystem
	Lifetime  *profile.Service
	Codex     *Codex
	Grant     capability.HandoffGrant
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
	// origin is that of the lifetime, whatever a test does to the grant.
	origin codexdomain.ProfileOrigin

	Records *Records
	Served  *Served
	Saved   *Saved
	Agency  *Agency
	// Project is the participant's right to the folders.
	Project capability.ProjectAccess
	Access  *access.Capability
	// Observation looks over the saved route, and Effects changes over it.
	Observation *observation.Capability
	Effects     *effect.Capability
}

func (e *Engine) Current(context.Context) (*capability.HandoffGrant, error) {
	e.counting.Lock()
	e.Reads++
	e.counting.Unlock()
	if e.Published != nil {
		return nil, e.Published
	}
	grant := e.Grant
	grant.Authority = Approval{e, grant.Selection}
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
func (e *Engine) Open(selected clientport.ProfileSelection, _ func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	client := &CodexClient{Codex: e.Codex, binding: selected.Binding(), dispatch: dispatch}
	e.Clients = append(e.Clients, client)
	return client, nil
}

// The agents of these tests hold no Codex, and their reading covers the project
// of the saved route alone.
func (e *Engine) Journal(_ context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
	if e.Published != nil {
		return nil, e.Published
	}
	if !binding.Same(e.Grant.Selection.Binding()) {
		return nil, task.ErrIdentity
	}
	recheck := func(_ context.Context, asked task.Binding) error {
		if asked != binding {
			return task.ErrIdentity
		}
		return e.Recheck
	}
	return &capability.HandoffGrant{Origin: e.Grant.Origin, Selection: Selection{Bound: binding}, Authority: Proofless{binding}, RecheckJournal: recheck,
		Sandbox: "workspace-write", ApprovalPolicy: "never", ExpiresAt: e.Grant.ExpiresAt, See: true}, nil
}
func (e *Engine) Stored(_ context.Context, binding task.Binding, _ bool) (publication.Candidate, error) {
	if !binding.Same(e.Grant.Selection.Binding()) {
		return publication.Candidate{}, task.ErrIdentity
	}
	return publication.Candidate{}, task.ErrUnavailable
}
func (e *Engine) Execute(context.Context, publication.Candidate) (*capability.HandoffGrant, error) {
	return nil, task.ErrUnavailable
}

// Approval is the authority of one read of the publication. It holds while that
// is still the one published, and for its exact binding.
type Approval struct {
	e        *Engine
	selected clientport.ProfileSelection
}

func (a Approval) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.selected.Binding(), nil
}
func (a Approval) Recheck(_ context.Context, binding task.Binding) error {
	if a.selected != a.e.Grant.Selection || binding != a.selected.Binding() {
		return task.ErrIdentity
	}
	return a.e.Recheck
}

// Proofless is the authority of a way that asks nothing of the folder.
type Proofless struct{ Bound task.Binding }

func (p Proofless) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, task.ErrUnsupported
}

func (p Proofless) Recheck(_ context.Context, binding task.Binding) error {
	if binding != p.Bound {
		return task.ErrIdentity
	}
	return nil
}

// Turns is what composition hands the lifetime.
func Turns(t *testing.T) *turn.Capability {
	t.Helper()
	made, err := turn.New(intent.Fingerprint, providerclient.NewProgress, Deadlines())
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// Deadlines is the real budget over the wall clock.
func Deadlines() *budget.Capability { return budget.New(time.Now, context.WithDeadline) }

// Grant is the saved route every run starts with.
func Grant() capability.HandoffGrant {
	root := task.Root{Path: "/fixture/project", Device: "1", Inode: "2", GitCommonDirectory: "/fixture/project/.git"}
	return capability.HandoffGrant{
		Origin:    codexdomain.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"},
		Selection: Selection{Bound: task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "workspace", Project: root, Writer: root, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)}},
		Sandbox:   "workspace-write", ApprovalPolicy: "on-request", ExpiresAt: time.Unix(2000, 0), See: true, Control: true,
		Capabilities: task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true},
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
	e := &Engine{T: t, Root: taskrepo.FilesystemRoot{ProfileID: "profile", Path: path, Device: uint64(st.Dev), Inode: uint64(st.Ino)}, Codex: NewCodex()}
	return e.Run(Grant())
}

// Run starts a lifetime over the same journal and the same Codex.
func (e *Engine) Run(g capability.HandoffGrant) *Engine {
	e.T.Helper()
	store, err := taskrepo.OpenFilesystem(e.Root)
	if err != nil {
		e.T.Fatal(err)
	}
	next := &Engine{T: e.T, Root: e.Root, Store: store, Codex: e.Codex, Grant: g, Revision: Head, origin: g.Origin}
	journal := &taskrepo.Profile{Journal: store, Retire: store.Close}
	next.Lifetime = profile.New(profile.Dependencies{OwnerID: g.Origin.OwnerID, ProfileID: g.Origin.ProfileID, BackendGeneration: g.Origin.BackendGeneration,
		Bound: func() bool { return true }, Journal: journal, Clients: next, Gate: &sync.Mutex{}, Closed: &atomic.Bool{},
		NewFlag: func() clientport.ProfileFlag { return &atomic.Bool{} }, Missing: func(v any) bool { return v == nil }})
	served, err := profile.NewHandoff(next.Lifetime, Turns(e.T))
	if err != nil {
		e.T.Fatal(err)
	}
	next.Records, next.Served = &Records{journal}, &Served{served}
	next.Saved, next.Agency = &Saved{next}, &Agency{next, next}
	next.Project = func(context.Context, publication.AgentProject) (bool, error) { return true, nil }
	if next.Access, err = access.New(access.Dependencies{Origin: g.Origin, Work: next.Agency, Agents: next.Agency, Clock: next}); err != nil {
		e.T.Fatal(err)
	}
	next.Observation = next.Observing(next.Saved)
	next.Effects = next.Changing(next.Observation, func() {})
	e.T.Cleanup(next.Stop)
	return next
}

// Observing is the look of this run with another saved route.
func (e *Engine) Observing(route capability.HandoffGrants) *observation.Capability {
	e.T.Helper()
	made, err := observation.New(observation.Dependencies{Origin: e.origin, Journal: e.Records, Lifetime: e.Served, Access: e.Access, Grants: route, Clock: e})
	if err != nil {
		e.T.Fatal(err)
	}
	return made
}

// Changing is the way a change of this run is sent, over another look and told
// of every launch.
func (e *Engine) Changing(looks capability.HandoffObservation, launched func()) *effect.Capability {
	e.T.Helper()
	made, err := effect.New(effect.Dependencies{Origin: e.origin, Journal: e.Records, Lifetime: e.Served, Access: e.Access, Observation: looks,
		Revisions: e, IDs: id.Random{}, Clock: e, Budget: Deadlines(), Launched: launched})
	if err != nil {
		e.T.Fatal(err)
	}
	return made
}

// Stop ends the lifetime of the run.
func (e *Engine) Stop() {
	if _, err := e.Lifetime.Close(context.Background(), profile.CloseCommand{}); err != nil {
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
func (e *Engine) Party(caller capability.HandoffCaller) capability.HandoffParty {
	return capability.HandoffParty{Caller: caller, Project: e.Project, Grants: e.Saved}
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
	e.Grant.See, e.Grant.Control, e.Published = false, false, task.ErrUnavailable
	return e
}

// Renumbered is the same grant after a reboot gave the volume another number.
func Renumbered(g capability.HandoffGrant) capability.HandoffGrant {
	chosen := g.Selection.(Selection)
	chosen.Bound.Project.Device, chosen.Bound.Writer.Device = "9", "9"
	g.Selection = chosen
	return g
}
