//go:build darwin || linux

package handoff

// The journal, the profile lifetime, the Task service, the handoff service and
// this server are the real ones. The Codex client, the publication, the lease
// and the revision reader are scripted, so nothing here says anything about a
// real Codex or a real connector.
import (
	"context"
	"encoding/json"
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
	effectcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	lifetimecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/lifetime"
	observationcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	launchclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/launch"
	profileclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/profile"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/tests/support/handofffixture"
)

type selection struct {
	binding task.Binding
}

func (s selection) Binding() task.Binding { return s.binding }

// server is the scripted Codex: the turns it has and how often it was written to.
type server struct {
	mu    sync.Mutex
	sent  int
	turns map[string]clientport.Observation
	// named has, per turn a send started, the message ID it opens with.
	named   map[string]string
	steered []string
	// lost drops the answer to a start, after its thread was recorded.
	lost bool
	// unread makes the work of an ended turn unreadable.
	unread bool
	// until has the latest time each kind of look was given.
	until map[string]time.Time
}

func scripting() *server {
	return &server{
		turns: map[string]clientport.Observation{},
		named: map[string]string{},
		until: map[string]time.Time{},
	}
}

// end completes a running turn.
func (s *server) end(turnID, result string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ended := s.turns[turnID]
	ended.Lifecycle, ended.Result = task.Completed, result
	s.turns[turnID] = ended
}

type providerStub struct {
	clientport.ProfileClient // Evidence, which no test here reads
	*server
	dispatch func(context.Context, task.Intent) error
	closed   atomic.Int32
}

func (c *providerStub) Ended() task.Reference       { return task.Reference{} }
func (c *providerStub) Close(context.Context) error { c.closed.Add(1); return nil }
func (c *providerStub) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{
		Create:   true,
		Continue: true,
		Message:  true,
		Cancel:   true,
	}, nil
}
func (c *providerStub) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, record := input.Dispatch, input.Progress

	if err := c.dispatch(ctx, d.Intent); err != nil {
		return task.Receipt{}, err
	}
	i, at := d.Intent, d.Intent.Expected
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent++
	switch i.Action {
	case task.Create, task.Continue:
		at.ThreadID, at.TurnID = "thread-"+i.TaskID, "turn-"+i.OperationID
		c.turns[at.TurnID] = clientport.Observation{
			Reference: at,
			Lifecycle: task.Running,
		}
		c.named[at.TurnID] = i.OperationID
		if c.lost {
			return task.Receipt{State: task.Uncertain}, record(task.Reference{ThreadID: at.ThreadID})
		}
	case task.Message:
		c.steered = append(c.steered, d.Message)
	case task.Cancel:
		stopped := c.turns[at.TurnID]
		stopped.Lifecycle = task.Interrupted
		c.turns[at.TurnID] = stopped
	}
	return task.Receipt{
		State:           task.Known,
		Reference:       at,
		Lifecycle:       task.Running,
		CancelRequested: i.Action == task.Cancel,
	}, record(at)
}
func (c *providerStub) Observe(ctx context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	at := input.At

	c.mu.Lock()
	defer c.mu.Unlock()
	c.until["observe"], _ = ctx.Deadline()
	return c.turns[at.TurnID], nil
}
func (c *providerStub) Lifecycle(ctx context.Context, input clientport.LifecycleParams) (task.Lifecycle, error) {
	binding, at := input.Binding, input.Turn

	seen, err := c.Observe(ctx, clientport.ObserveParams{
		Binding: binding,
		At:      at,
	})
	return seen.Lifecycle, err
}
func (c *providerStub) Evidence(_ context.Context, input clientport.EvidenceParams) (task.TurnEvidence, error) {
	at := input.At

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unread {
		return task.TurnEvidence{}, domain.ErrUnknown
	}
	return task.TurnEvidence{
		Reference:        at,
		Lifecycle:        task.Completed,
		ReportedCommands: []task.ReportedCommand{{ReportedExitCode: 0, HasExitCode: true}, {}},
		CommandCount:     2,
		ReportedPaths:    []string{"src/a.go"},
		FileChangeCount:  1,
		Gaps:             []task.EvidenceGap{task.GapHistory},
	}, nil
}
func (c *providerStub) FindSteering(context.Context, clientport.FindSteeringParams) (*string, error) {
	return nil, domain.ErrUnsupported
}
func (c *providerStub) FindNewTurn(ctx context.Context, input clientport.FindNewTurnParams) (*string, error) {
	messageID := input.MessageID

	c.mu.Lock()
	defer c.mu.Unlock()
	c.until["new turn"], _ = ctx.Deadline()
	for turnID, identity := range c.named {
		if identity == messageID {
			return &turnID, nil
		}
	}
	return nil, nil
}

// approved is the publication an owner granted, and the lifetime's clients.
type approved struct {
	server  *server
	grant   capabilityport.HandoffGrant
	clients []*providerStub
}

func (a *approved) Current(context.Context) (*capabilityport.HandoffGrant, error) {
	grant := a.grant
	grant.Authority = a
	grant.RecheckJournal = grant.Authority.Recheck
	return &grant, nil
}

// The agents of these tests hold no Codex, and their reading covers the project
// of the saved route alone.
func (a *approved) Journal(_ context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	if !binding.Same(a.grant.Selection.Binding()) {
		return nil, domain.ErrIdentity
	}
	grant := a.grant
	grant.Selection, grant.Authority, grant.RecheckJournal = selection{binding}, a, a.Recheck
	grant.ApprovalPolicy, grant.Control, grant.Capabilities = "never", false, task.Capabilities{}
	return &grant, nil
}
func (a *approved) Stored(_ context.Context, input capabilityport.StoredParams) (publication.Candidate, error) {
	binding := input.Binding

	if !binding.Same(a.grant.Selection.Binding()) {
		return publication.Candidate{}, domain.ErrIdentity
	}
	return a.listed(), nil
}
func (a *approved) Projects(context.Context) (capabilityport.Projects, error) {
	return capabilityport.Projects{Candidates: []publication.Candidate{a.listed()}}, nil
}
func (a *approved) listed() publication.Candidate {
	return handofffixture.Candidate(a.grant.Selection.Binding(), a.grant.ComputerGeneration, a.grant.ExpiresAt)
}
func (a *approved) Execute(context.Context, publication.Candidate) (*capabilityport.HandoffGrant, error) {
	grant := a.grant
	grant.Authority, grant.RecheckJournal, grant.ApprovalPolicy = a, a.Recheck, "never"
	return &grant, nil
}
func (a *approved) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.grant.Selection.Binding(), nil
}
func (a *approved) Recheck(context.Context, task.Binding) error { return nil }
func (a *approved) Head(context.Context, task.Root) (string, error) {
	return head, nil
}
func (a *approved) Now() time.Time { return time.Now() }
func (a *approved) Open(input clientport.OpenParams) (clientport.ProfileClient, error) {
	dispatch := input.Dispatch

	c := &providerStub{
		server:   a.server,
		dispatch: dispatch,
	}
	a.clients = append(a.clients, c)
	return c, nil
}

func journal(t *testing.T) *admissioncap.Profile {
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
	store, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{
		ProfileID: "profile",
		Path:      path,
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &admissioncap.Profile{
		Journal:   store,
		Standings: taskrepo.Standings{},
	}
}

// profileOpens is an opening that a case writes as a function.
type profileOpens func() (capabilityport.Profile, error)

func (f profileOpens) Open() (capabilityport.Profile, error) { return f() }

// lent is the access to a slot, each answer of which a case may replace.
type lent struct {
	admit     func(context.Context, publication.AgentProject) (bool, error)
	read      func(context.Context) (*capabilityport.HandoffLease, error)
	write     func(context.Context) (*capabilityport.HandoffLease, error)
	published func(context.Context) error
	stopped   func(context.Context) func(context.Context) bool
}

func (l *lent) AdmitProject(ctx context.Context, project publication.AgentProject) (bool, error) {
	return l.admit(ctx, project)
}

func (l *lent) LendRead(ctx context.Context) (*capabilityport.HandoffLease, error) {
	return l.read(ctx)
}

func (l *lent) LendWrite(ctx context.Context) (*capabilityport.HandoffLease, error) {
	return l.write(ctx)
}

func (l *lent) Published(ctx context.Context) error {
	return l.published(ctx)
}

func (l *lent) Stopped(call context.Context) func(context.Context) bool {
	return l.stopped(call)
}

// engine is one run over the real journal, lifetime, services and server.
type engine struct {
	known       *server
	publication *approved
	shared      capabilityport.Lifetime
	run         *handoffcap.Capability
	methods     map[string]envelope.Method
	opens       int
	// writes has the kind of each lease a call took, and lease the end of the last.
	writes []bool
	lease  time.Time
}

// project is the ID the one listed project is created by.
func (e *engine) project() string {
	return handofffixture.ProjectID(e.publication.grant.Selection.Binding())
}

// turns is what composition hands the lifetime.
func turns(t *testing.T) *turncap.Capability {
	t.Helper()
	made, err := turncap.New(providerclient.Client{}, deadlines())
	if err != nil {
		t.Error(err)
	}
	return made
}

func running(t *testing.T) *engine {
	t.Helper()
	root := task.Root{
		Path:               "/fixture/project",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/fixture/project/.git",
	}
	e := &engine{known: scripting()}
	e.publication = &approved{
		server: e.known,
		grant: capabilityport.HandoffGrant{
			Origin: codex.ProfileOrigin{
				ProfileID:         "profile",
				BackendGeneration: "generation",
				OwnerID:           "owner",
			},
			Selection: selection{task.Binding{
				Provider:     task.Codex,
				ProfileID:    "profile",
				HostID:       "codex",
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
			ExpiresAt:      time.Now().Add(time.Hour),
			See:            true,
			Control:        true,
			Capabilities: task.Capabilities{
				Create:   true,
				Continue: true,
				Message:  true,
				Cancel:   true,
			},
		},
	}
	var kept *admissioncap.Profile
	e.shared = lifetimecap.New(nil, profileOpens(func() (capabilityport.Profile, error) {
		e.opens++
		kept = journal(t)
		made, err := profilecap.New(profilecap.Deps{
			OwnerID:           "owner",
			ProfileID:         "profile",
			BackendGeneration: "generation",
			Parent:            joined{},
			Journal:           kept,
			Clients:           e.publication,
			Gate:              &sync.Mutex{},
			Closed:            &atomic.Bool{},
			Turns:             turns(t),
			Flags:             profileclient.New(),
		})
		if err != nil {
			return nil, err
		}
		return made, nil
	}), systemclock.System{}, time.Now)
	leased := func(write bool) func(context.Context) (*capabilityport.HandoffLease, error) {
		return func(context.Context) (*capabilityport.HandoffLease, error) {
			e.writes, e.lease = append(e.writes, write), time.Now().Add(20*time.Second)
			return &capabilityport.HandoffLease{
				Deadline: e.lease,
				Current:  func(context.Context) error { return nil },
			}, nil
		}
	}
	e.run = handoffcap.New(handoffcap.Deps{
		Rights: task.HandoffRights{
			See:     true,
			Control: true,
		},
		Lifetime:  e.shared,
		Deadlines: systemclock.System{},
		Agents:    idle,
		Daemon:    idle,
		Discovery: idle,
		Clock:     e.publication,
		Open: handoffOpener(func(launched func()) (none capabilityport.HandoffParts, err error) {
			span, err := e.shared.Open()
			if err != nil {
				return none, err
			}
			may, err := accesscap.New(accesscap.Deps{
				Origin: e.publication.grant.Origin,
				Work:   e.publication,
				Agents: e.publication,
				Clock:  e.publication,
			})
			if err != nil {
				return none, err
			}
			looks, err := observationcap.New(observationcap.Deps{
				Origin:   e.publication.grant.Origin,
				Journal:  kept,
				Lifetime: span,
				Access:   may,
				Grants:   e.publication,
				Clock:    e.publication,
			})
			if err != nil {
				return none, err
			}
			changes, err := effectcap.New(effectcap.Deps{
				Origin:      e.publication.grant.Origin,
				Journal:     kept,
				Lifetime:    span,
				Access:      may,
				Observation: looks,
				Revisions:   e.publication,
				IDs:         id.Random{},
				Clock:       e.publication,
				Budget:      deadlines(),
				Launches:    launchclient.New(launched),
				Projects:    e.publication,
			})
			return capabilityport.HandoffParts{
				Origin:      e.publication.grant.Origin,
				Journal:     kept,
				Lifetime:    span,
				Access:      may,
				Observation: looks,
				Projects:    e.publication,
				Effects:     changes,
			}, err
		}),
	})
	e.methods = methods(handoffsvc.New(handoffsvc.Deps{
		Rights: task.HandoffRights{
			See:     true,
			Control: true,
		},
		Run:       e.run,
		Grants:    e.publication,
		Revisions: e.publication,
		Budget:    deadlines(),
		Clock:     e.publication,
		Deadlines: systemclock.System{},
		Slot: capabilityport.HandoffSlot{
			Client: task.ChatGPT,
			Access: &lent{
				admit:     func(context.Context, publication.AgentProject) (bool, error) { return true, nil },
				read:      leased(false),
				write:     leased(true),
				published: func(context.Context) error { return nil },
				stopped:   envelope.StopOf,
			},
		},
	}))
	t.Cleanup(func() { _ = e.run.Retire(context.Background()) })
	return e
}

func (e *engine) status(t *testing.T, taskID string) (status wire.TaskHandoffStatus) {
	t.Helper()
	call(t, e.methods, "task.handoff.status", "", wire.TaskHandoffStatusRequest{TaskId: taskID}, &status)
	return status
}

func (e *engine) start(t *testing.T) (made wire.TaskHandoffMutation) {
	t.Helper()
	create := wire.TaskHandoffCreate{
		DeadlineMillis:   deadline(),
		ProjectId:        e.project(),
		ExpectedRevision: head,
		Message:          "do the work",
	}
	out := call(t, e.methods, "task.handoff.create", "operation-one", create, nil)
	if err := json.Unmarshal(out.Data, &made); err != nil {
		t.Fatal(out.Status, out.Code, err)
	}
	return made
}

func TestATaskIsSteeredStoppedAndFollowedUpThroughTheServer(t *testing.T) {
	e := running(t)
	made := e.start(t)
	follow := func(dispatch, message string) wire.TaskHandoffFollow {
		return wire.TaskHandoffFollow{
			DeadlineMillis: deadline(),
			TaskId:         made.TaskId,
			DispatchId:     dispatch,
			Message:        message,
		}
	}
	if status := e.status(t, made.TaskId); !status.Observed || !status.Capabilities.Message || !status.Capabilities.Cancel || status.Capabilities.Continue {
		t.Fatal(status)
	}
	var steered wire.TaskHandoffMutation
	call(t, e.methods, "task.handoff.message", "operation-message", follow("operation-one", "also the tests"), &steered)
	if steered.Receipt.State != "known" || steered.DispatchId == nil || *steered.DispatchId != "operation-one" || len(e.known.steered) != 1 {
		t.Fatal(steered, e.known.steered)
	}
	// A repeat answers from the journal and steers nothing again.
	call(t, e.methods, "task.handoff.message", "operation-message", follow("operation-one", "also the tests"), &steered)
	if steered.Receipt.State != "known" || len(e.known.steered) != 1 || e.known.sent != 2 {
		t.Fatal("a second steer", steered, e.known.steered, e.known.sent)
	}
	if out := call(t, e.methods, "task.handoff.message", "operation-other", follow("operation-past", "late"), nil); out.Status != "refused" || out.Code != "TASK_DISPATCH_CHANGED" {
		t.Fatal(out.Status, out.Code)
	}

	var stopped wire.TaskHandoffStopped
	stop := wire.TaskHandoffStop{
		DeadlineMillis: deadline(),
		TaskId:         made.TaskId,
		DispatchId:     "operation-one",
	}
	call(t, e.methods, "task.handoff.stop", "operation-stop", stop, &stopped)
	if !stopped.Requested || !stopped.Ended || stopped.Receipt.State != "known" || e.known.sent != 3 {
		t.Fatal(stopped, e.known.sent)
	}
	stop.DeadlineMillis = deadline()
	call(t, e.methods, "task.handoff.stop", "operation-stop", stop, &stopped)
	if !stopped.Requested || e.known.sent != 3 {
		t.Fatal("a second stop", stopped, e.known.sent)
	}
	if status := e.status(t, made.TaskId); status.Row.Lifecycle != "interrupted" || !status.Capabilities.Continue || status.Capabilities.Message || status.Capabilities.Cancel {
		t.Fatal(status)
	}

	var next wire.TaskHandoffMutation
	call(t, e.methods, "task.handoff.continue", "operation-next", follow("operation-one", "once more"), &next)
	if next.Receipt.State != "known" || next.DispatchId == nil || *next.DispatchId != "operation-next" || e.known.sent != 4 {
		t.Fatal(next, e.known.sent)
	}
	call(t, e.methods, "task.handoff.continue", "operation-next", follow("operation-one", "once more"), &next)
	if e.known.sent != 4 {
		t.Fatal("a second turn", e.known.sent)
	}
}

// Each look at Codex leaves the call the time to tell what it already knows.
func TestALookTakesOnlyTheExecutionPartOfACall(t *testing.T) {
	e := running(t)
	e.known.lost = true
	made := e.start(t)
	if made.Receipt.State != "outcome_unknown" {
		t.Fatal(made)
	}
	status := e.status(t, made.TaskId)
	if status.Row.Pending != nil || status.Row.Lifecycle != "running" || status.Row.DispatchId == nil || *status.Row.DispatchId != "operation-one" || e.known.sent != 1 {
		t.Fatal("the lost turn was not found", status, e.known.sent)
	}
	bounded := func(look string) {
		t.Helper()
		if until := e.known.until[look]; until.IsZero() || e.lease.Sub(until) < 2*time.Second {
			t.Fatal(look, "may use the whole call", e.lease.Sub(until))
		}
	}
	bounded("new turn")
	bounded("observe")

	e.known.end("turn-operation-one", "done")
	asked := true
	var evidenced wire.TaskHandoffStatus
	call(t, e.methods, "task.handoff.status", "", wire.TaskHandoffStatusRequest{
		TaskId:          made.TaskId,
		IncludeEvidence: &asked,
	}, &evidenced)
	if said := evidenced.Evidence; said == nil || said.CommandCount != 2 || len(said.ReportedCommands) != 2 ||
		said.ReportedCommands[0].ReportedExitCode == nil || *said.ReportedCommands[0].ReportedExitCode != 0 || said.ReportedCommands[1].ReportedExitCode != nil ||
		len(said.ReportedPaths) != 1 || said.ReportedPaths[0].Path != "src/a.go" || len(said.Gaps) != 1 || said.Gaps[0].Kind != "history_completeness" ||
		evidenced.EvidenceState == nil || *evidenced.EvidenceState != "read" {
		t.Fatal(evidenced.Evidence, evidenced.EvidenceState)
	}
	if plain := e.status(t, made.TaskId); plain.Evidence != nil || plain.EvidenceState != nil {
		t.Fatal("evidence that was not asked for", plain)
	}
	// A turn whose work cannot be read is still a turn that ended.
	e.known.unread = true
	var unread wire.TaskHandoffStatus
	call(t, e.methods, "task.handoff.status", "", wire.TaskHandoffStatusRequest{
		TaskId:          made.TaskId,
		IncludeEvidence: &asked,
	}, &unread)
	if unread.Evidence != nil || !unread.Observed || unread.Row.Lifecycle != "completed" ||
		unread.EvidenceState == nil || *unread.EvidenceState != "unreadable" {
		t.Fatal(unread)
	}
}

// waited begins a create behind another change that has its turn. It answers only
// once ending is closed or the other change gives its turn back.
func (e *engine) waited(t *testing.T, ctx context.Context, ending <-chan struct{}) (release func(), answered <-chan *envelope.Outcome) {
	t.Helper()
	span, err := e.shared.Open()
	if err != nil {
		t.Fatal(err)
	}
	turnID, err := span.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(turnID)
	t.Cleanup(release)
	raw, err := json.Marshal(wire.TaskHandoffCreate{
		DeadlineMillis:   deadline(),
		ProjectId:        e.project(),
		ExpectedRevision: head,
		Message:          "do the work",
	})
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan *envelope.Outcome, 1)
	go func() {
		got, _ := e.methods["task.handoff.create"].Handle(ctx, envelope.Request{
			OperationID: "operation-one",
			Body:        raw,
			Ending:      ending,
		})
		out <- got
	}()
	select {
	case got := <-out:
		t.Fatal("the change did not wait", got)
	case <-time.After(50 * time.Millisecond):
	}
	return release, out
}

// unsent is a change that a Stop ended before anything was sent.
func (e *engine) unsent(t *testing.T, answered <-chan *envelope.Outcome) {
	t.Helper()
	select {
	case out := <-answered:
		if out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" || out.Data != nil || e.known.sent != 0 {
			t.Fatal(out.Status, out.Code, e.known.sent)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the change outlived the Stop")
	}
}

// The owner's own stop of a task may be inside and wait for Codex. A Stop of the
// connector does not reach it, and a change that waits behind it is over.
func TestAChangeThatWaitsForItsTurnEndsWithItsConnector(t *testing.T) {
	e, over := running(t), make(chan struct{})
	_, answered := e.waited(t, context.Background(), over)
	close(over)
	e.unsent(t, answered)
}

// A Stop that stands against the connection of a call is asked of the call itself,
// as the transport carries it: also one that began while the change waited and that
// has not reached its end.
func TestAChangeSendsNothingWhileAStopStandsAgainstItsConnection(t *testing.T) {
	e, stands := running(t), &atomic.Bool{}
	release, answered := e.waited(t, envelope.WithStop(context.Background(), func(context.Context) bool { return stands.Load() }), make(chan struct{}))
	stands.Store(true)
	release()
	e.unsent(t, answered)
}

func TestATaskIsCreatedAndReadThroughTheSharedLifetime(t *testing.T) {
	e := running(t)
	known, published, shared, run, methods := e.known, e.publication, e.shared, e.run, e.methods

	var catalogued wire.TaskHandoffCatalogue
	call(t, methods, "task.handoff.catalogue", "", struct{}{}, &catalogued)
	if len(catalogued.Projects) != 1 || catalogued.Projects[0].Revision == nil || *catalogued.Projects[0].Revision != head || !catalogued.Projects[0].Capabilities.Create {
		t.Fatal(catalogued)
	}
	create := wire.TaskHandoffCreate{
		DeadlineMillis:   deadline(),
		ProjectId:        e.project(),
		ExpectedRevision: strings.Repeat("f", 40),
		Message:          "do the work",
	}
	if out := call(t, methods, "task.handoff.create", "operation-stale", create, nil); out.Status != "refused" || out.Code != "TASK_REVISION_CHANGED" || out.Data != nil {
		t.Fatal(out.Status, out.Code)
	}
	create.ExpectedRevision, create.ProjectId = head, "p-unlisted"
	if out := call(t, methods, "task.handoff.create", "operation-unlisted", create, nil); out.Status != "refused" || out.Code != "TASK_AGENT_PROJECT_CHANGED" || out.Data != nil {
		t.Fatal(out.Status, out.Code)
	}
	create.ProjectId = e.project()
	var made, again wire.TaskHandoffMutation
	e.writes = nil
	call(t, methods, "task.handoff.create", "operation-one", create, &made)
	if !made.Accepted || made.Receipt.State != "known" || made.DispatchId == nil || *made.DispatchId != "operation-one" || known.sent != 1 || len(e.writes) != 1 || !e.writes[0] {
		t.Fatal(made, known.sent, e.writes)
	}
	create.DeadlineMillis = deadline()
	call(t, methods, "task.handoff.create", "operation-one", create, &again)
	if again.TaskId != made.TaskId || known.sent != 1 {
		t.Fatal("a repeat sent a second turn", again, known.sent)
	}
	second := create
	second.DeadlineMillis = deadline()
	if out := call(t, methods, "task.handoff.create", "operation-two", second, nil); out.Status != "refused" || out.Code != "TASK_PROJECT_BUSY" {
		t.Fatal("a second worker in one folder", out.Status, out.Code)
	}

	var listed wire.TaskHandoffList
	e.writes = nil
	call(t, methods, "task.handoff.list", "", wire.TaskHandoffListRequest{}, &listed)
	if len(listed.Rows) != 1 || listed.Rows[0].TaskId != made.TaskId || listed.Rows[0].Lifecycle != "running" || len(e.writes) != 1 || e.writes[0] {
		t.Fatal(listed, e.writes)
	}
	turnID := "turn-operation-one"
	known.end(turnID, "done")
	var status wire.TaskHandoffStatus
	call(t, methods, "task.handoff.status", "", wire.TaskHandoffStatusRequest{TaskId: made.TaskId}, &status)
	if status.Row.Lifecycle != "completed" || status.Reference.TurnId == nil || *status.Reference.TurnId != turnID || status.Capabilities.Create {
		t.Fatal(status)
	}
	var result wire.TaskHandoffResult
	call(t, methods, "task.handoff.result", "", wire.TaskHandoffResultRequest{
		TaskId:     made.TaskId,
		DispatchId: "operation-one",
	}, &result)
	if result.Text != "done" || !result.Retained || result.Lifecycle != "completed" {
		t.Fatal(result)
	}
	var operation wire.TaskHandoffOperation
	call(t, methods, "task.handoff.operation", "", wire.TaskHandoffOperationRequest{OperationId: "operation-one"}, &operation)
	if operation.Action != "create" || operation.TaskId != made.TaskId || !operation.Accepted {
		t.Fatal(operation)
	}
	if out := call(t, methods, "task.handoff.operation", "", wire.TaskHandoffOperationRequest{OperationId: "operation-stale"}, nil); out.Status != "refused" || out.Code != "TASK_NOT_FOUND" {
		t.Fatal("a refused create was stored", out.Status, out.Code)
	}

	// The run ends once: every client is closed and nothing is served after.
	if err := run.Retire(context.Background()); err != nil || e.opens != 1 {
		t.Fatal(err, e.opens)
	}
	for _, c := range published.clients {
		if c.closed.Load() == 0 {
			t.Fatal("a client outlived the run")
		}
	}
	if out := call(t, methods, "task.handoff.list", "", wire.TaskHandoffListRequest{}, nil); out.Status != "unavailable" || out.Code != "TASK_UNAVAILABLE" {
		t.Fatal(out.Status, out.Code)
	}
	if _, err := shared.Open(); err != domain.ErrUnavailable {
		t.Fatal("the lifetime reopened", err)
	}
}

// idleOwner is an owner that has nothing to end.
type idleOwner struct{}

func (idleOwner) Close(context.Context) error { return nil }

var idle idleOwner

type joined struct{}

func (joined) Bound() bool {
	return true
}

type handoffOpener func(func()) (capabilityport.HandoffParts, error)

func (f handoffOpener) Open(launched func()) (capabilityport.HandoffParts, error) {
	return f(launched)
}
