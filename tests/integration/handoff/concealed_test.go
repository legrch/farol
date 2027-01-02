//go:build darwin || linux

package handoff_test

// The journal, the profile lifetime, the Task and handoff services, the RPC
// server, the reading of the publication, Computer's answer about the
// participant, both of their peers and the repositories on disk are the real
// ones. The saved route, the Codex client, the lease and the revision reader are
// scripted, and the fence of the journal is said by a wrapper.
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"
	"golang.org/x/sys/unix"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerapprovalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	computerpublicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	accesscap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	effectcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	observationcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	gitclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/git"
	launchclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/launch"
	profileclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/profile"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	taskapprovalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	taskpublicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/tests/support/handofffixture"
	"github.com/legrch/farol/tests/support/memorygrants"
)

// host is one approved folder with two repositories in it, each with one task of
// an agent: "one" whose turn ended and "two" whose start was never answered.
type host struct {
	t         *testing.T
	workspace string
	roots     map[string]task.Root
	// binding is the saved route's, of the project that is asked of it now.
	binding task.Binding

	grant     authority.Approval
	published computerpublicationpeer.Current
	absent    bool

	// excluded takes the folder from the participant, at once or after so many
	// answers, and renamed has Computer name another common directory.
	excluded bool
	renamed  bool
	after    int
	answers  int

	fenced  atomic.Bool
	methods map[string]envelope.Method
	tasks   map[string]string
}

func (h *host) Agent(ctx context.Context, q executioncap.AgentQuery) (*executioncap.AgentResult, error) {
	h.answers++
	participant, grant := h.participant()
	if h.excluded || h.after != 0 && h.answers > h.after {
		participant.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: q.Root}}
	}
	stored := memorygrants.New()
	stored.PutParticipant(participant)
	stored.PutApproval(grant)
	asked := hostTurn{authority.Binding{
		Identity:      participant.Grant.Identity,
		ParticipantID: participant.ParticipantID,
		TurnID:        "turn",
	}}
	service, err := executioncap.New(stored, asked, h, connector.ExecutionCeiling{
		Participant: participant,
		Approval:    grant,
	})
	if err != nil {
		return nil, err
	}
	out, err := service.Agent(ctx, q)
	if err == nil && h.renamed {
		out.GitCommonDirectory = "/other/.git"
	}
	return out, err
}

func (h *host) participant() (authority.Participant, authority.Approval) {
	a := h.grant.Clone()
	grant, err := authority.Derive(a, authority.Admission{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 1,
		},
		AuthorityID:        "authority",
		ComputerID:         a.ComputerID,
		ComputerGeneration: a.Generation,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        h.workspace,
				Mode:        authority.Subtree,
				Access:      authority.WriteAccess,
			}},
			Capabilities: a.Capabilities,
			Commands:     a.Commands,
			Network:      a.Network,
			ExpiresAt:    a.ExpiresAt,
		},
	}, time.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{
		ParticipantID:     "main",
		Role:              authority.Main,
		MutationOwnership: authority.TaskOwnership,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return *participant, a
}

type hostTurn struct {
	binding authority.Binding
}

func (c hostTurn) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	binding := c.binding
	return inspect(&binding)
}

// publish says to agents what the approval is now.
func (h *host) publish(grant authority.Approval) {
	h.t.Helper()
	carried, err := taskpublicationpeer.Carrier{Join: unjoined{}}.Carry(context.Background(), &sourcepeer.Facts{Settings: []byte(`{"status":"parsed","tasks":null,"nativeHosts":{"generation":"4","route":null,"host":null},` +
		`"computer":{"computerId":"computer","generation":"1","workspaces":[]},"setup":{"verified":null,"reachable":"unknown","outcomeUnknown":false}}`)}, computerapprovalpeer.Project(grant))
	if err != nil {
		h.t.Fatal(err)
	}
	h.published = computerpublicationpeer.Current{
		Published: true,
		Fence:     "3",
		Revision:  3,
		ExpiresAt: grant.ExpiresAt,
		Carried:   carried,
	}
}

func (h *host) Identity(context.Context) (computerpublicationpeer.Identity, bool) {
	return computerpublicationpeer.Identity{
		ProfileID:         "profile",
		BackendGeneration: "generation",
		OwnerID:           "owner",
	}, !h.absent
}

func (h *host) WithCurrent(_ context.Context, inspect func(computerpublicationpeer.Current) error) error {
	return inspect(h.published)
}

func (h *host) origin() codex.ProfileOrigin {
	return codex.ProfileOrigin{
		ProfileID:         "profile",
		BackendGeneration: "generation",
		OwnerID:           "owner",
	}
}

func (h *host) Current(context.Context) (*capabilityport.HandoffGrant, error) {
	return &capabilityport.HandoffGrant{
		Origin:             h.origin(),
		ComputerGeneration: 1,
		Selection:          routed{h.binding},
		Authority:          h,
		RecheckJournal:     h.Recheck,
		Sandbox:            "workspace-write",
		ApprovalPolicy:     "on-request",
		ExpiresAt:          time.Now().Add(time.Hour),
		See:                true,
		Control:            true,
		Capabilities: task.Capabilities{
			Create:   true,
			Continue: true,
			Message:  true,
			Cancel:   true,
		},
	}, nil
}
func (h *host) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return h.binding, nil
}
func (h *host) Recheck(context.Context, task.Binding) error     { return nil }
func (h *host) Head(context.Context, task.Root) (string, error) { return revision, nil }
func (h *host) Now() time.Time                                  { return time.Now() }
func (h *host) Stored(context.Context, capabilityport.StoredParams) (publication.Candidate, error) {
	return publication.Candidate{}, domain.ErrUnavailable
}
func (h *host) Projects(context.Context) (capabilityport.Projects, error) {
	var listed []publication.Candidate
	for _, project := range []string{"one", "two"} {
		listed = append(listed, handofffixture.Candidate(h.bound(project), 1, time.Now().Add(time.Hour)))
	}
	return capabilityport.Projects{Candidates: listed}, nil
}

func (h *host) bound(project string) task.Binding {
	return task.Binding{
		Provider:     task.Codex,
		ProfileID:    "profile",
		HostID:       "host",
		ProjectID:    project,
		WorkspaceID:  "work",
		Project:      h.roots[project],
		Writer:       h.roots[project],
		ModelAlias:   "alias",
		Model:        "model",
		Effort:       "high",
		ConfigDigest: strings.Repeat("a", 64),
	}
}

// listing grants work on a listed project as the saved route is scripted, and
// reads stored work as the real agent grants do.
type listing struct {
	capabilityport.AgentGrants
	h *host
}

func (l listing) Execute(ctx context.Context, candidate publication.Candidate) (*capabilityport.HandoffGrant, error) {
	grant, err := l.h.Current(ctx)
	if err == nil {
		grant.Selection, grant.ApprovalPolicy = routed{candidate.Binding}, "never"
	}
	return grant, err
}

func (h *host) Open(input clientport.OpenParams) (clientport.ProfileClient, error) {
	dispatch := input.Dispatch

	return &answering{dispatch: dispatch}, nil
}

type routed struct {
	binding task.Binding
}

func (r routed) Binding() task.Binding { return r.binding }

// answering is a Codex that never answers the start in the project "two".
type answering struct {
	clientport.ProfileClient
	dispatch func(context.Context, task.Intent) error
}

func (*answering) Ended() task.Reference       { return task.Reference{} }
func (*answering) Close(context.Context) error { return nil }
func (*answering) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{
		Create:   true,
		Continue: true,
		Message:  true,
		Cancel:   true,
	}, nil
}
func (c *answering) DispatchObserved(ctx context.Context, input clientport.DispatchObservedParams) (task.Receipt, error) {
	d, record := input.Dispatch, input.Progress

	if err := c.dispatch(ctx, d.Intent); err != nil {
		return task.Receipt{}, err
	}
	at := task.Reference{ThreadID: "thread-" + d.Intent.TaskID}
	if d.Intent.Binding.ProjectID == "two" {
		return task.Receipt{State: task.Uncertain}, record(at)
	}
	at.TurnID = "turn-" + d.Intent.OperationID
	return task.Receipt{
		State:     task.Known,
		Reference: at,
		Lifecycle: task.Running,
	}, record(at)
}
func (*answering) Observe(_ context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	at := input.At

	return clientport.Observation{
		Reference: at,
		Lifecycle: task.Completed,
		Result:    "done",
	}, nil
}
func (*answering) FindNewTurn(context.Context, clientport.FindNewTurnParams) (*string, error) {
	return nil, nil
}

type unjoined struct{}

func (unjoined) FindPublication(context.Context, capabilityport.FindPublicationParams) (*publication.Publication, error) {
	return nil, nil
}

type wrapped struct {
	capabilityport.ProfileJournal
	on *atomic.Bool
}

func (w wrapped) Fenced() bool { return w.on.Load() }
func (w wrapped) FindTask(ctx context.Context, taskID string) (*repoport.Snapshot, error) {
	found, err := w.ProfileJournal.FindTask(ctx, taskID)
	if found == nil && err == nil && w.on.Load() {
		err = domain.ErrUnknown
	}
	return found, err
}
func (w wrapped) FindOperation(ctx context.Context, operationID string) (*repoport.OperationRecord, error) {
	found, err := w.ProfileJournal.FindOperation(ctx, operationID)
	if found == nil && err == nil && w.on.Load() {
		err = domain.ErrUnknown
	}
	return found, err
}

// repository writes the Git metadata of one commit by hand.
func repository(t *testing.T, path string) {
	t.Helper()
	write(t, map[string]string{
		path + "/.git/HEAD":            "ref: refs/heads/main\n",
		path + "/.git/config":          "[core]\n\trepositoryformatversion = 0\n",
		path + "/.git/refs/heads/main": revision + "\n",
		path + "/.git/objects/keep":    "",
	})
}

func write(t *testing.T, files map[string]string) {
	t.Helper()
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func hosted(t *testing.T) *host {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &host{
		t:         t,
		workspace: base + "/work",
		roots:     map[string]task.Root{},
		tasks:     map[string]string{},
	}
	for _, project := range []string{"one", "two"} {
		repository(t, h.workspace+"/"+project)
		if h.roots[project], err = (gitclient.Client{}).Repository(context.Background(), h.workspace+"/"+project); err != nil {
			t.Fatal(err)
		}
	}
	h.grant = authority.Approval{
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   1,
		Commands:     authority.FullCommands,
		Network:      authority.ApprovedNetwork,
		ExpiresAt:    time.Now().Add(time.Hour),
		Capabilities: []authority.Capability{authority.Read, authority.Write, authority.Shell},
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        h.workspace,
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
	}
	h.publish(h.grant)

	journalRoot := base + "/journal"
	if err := os.Mkdir(journalRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(journalRoot, &st); err != nil {
		t.Fatal(err)
	}
	stored, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{
		ProfileID: "profile",
		Path:      journalRoot,
		Device:    uint64(st.Dev),
		Inode:     uint64(st.Ino),
	})
	if err != nil {
		t.Fatal(err)
	}
	journal := &admissioncap.Profile{
		Journal:   stored,
		Standings: taskrepo.Standings{},
	}
	limits := budgetcap.New(time.Now, systemclock.System{})
	turns, err := turncap.New(providerclient.Client{}, limits)
	if err != nil {
		t.Fatal(err)
	}
	lifetime, err := profilecap.New(profilecap.Deps{
		OwnerID:           "owner",
		ProfileID:         "profile",
		BackendGeneration: "generation",
		Parent:            joined{},
		Journal:           journal,
		Clients:           h,
		Gate:              &sync.Mutex{},
		Closed:            &atomic.Bool{},
		Turns:             turns,
		Flags:             profileclient.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	agents := &taskpublicationpeer.AgentGrants{
		Agents: taskpublicationpeer.Agents{
			Publication: taskpublicationpeer.New(h, func(string) bool { return true }),
			Settings:    settingsclient.JSONDecoder{},
			Now:         time.Now,
		},
		HostID: "host",
		Now:    time.Now,
	}
	may, err := accesscap.New(accesscap.Deps{
		Origin: h.origin(),
		Work:   h,
		Agents: listing{agents, h},
		Clock:  h,
	})
	if err != nil {
		t.Fatal(err)
	}
	looks, err := observationcap.New(observationcap.Deps{
		Origin:   h.origin(),
		Journal:  wrapped{journal, &h.fenced},
		Lifetime: lifetime,
		Access:   may,
		Grants:   h,
		Clock:    h,
	})
	if err != nil {
		t.Fatal(err)
	}
	open := func(launched func()) (capabilityport.HandoffParts, error) {
		changes, err := effectcap.New(effectcap.Deps{
			Origin:      h.origin(),
			Journal:     wrapped{journal, &h.fenced},
			Lifetime:    lifetime,
			Access:      may,
			Observation: looks,
			Revisions:   h,
			IDs:         id.Random{},
			Clock:       h,
			Budget:      limits,
			Launches:    launchclient.New(launched),
			Projects:    h,
		})
		return capabilityport.HandoffParts{
			Origin:      h.origin(),
			Journal:     wrapped{journal, &h.fenced},
			Lifetime:    lifetime,
			Access:      may,
			Observation: looks,
			Projects:    h,
			Effects:     changes,
		}, err
	}
	run := handoffcap.New(handoffcap.Deps{
		Rights: task.HandoffRights{
			See:    true,
			Create: true,
		},
		Clock:     h,
		Deadlines: systemclock.System{},
		Agents:    idle,
		Daemon:    idle,
		Discovery: idle,
		Lifetime: concealedRetirement(func(ctx context.Context, join func(context.Context) bool) error {
			err := lifetime.Close(ctx)
			join(ctx)
			return err
		}),
		Open: concealedOpener(open),
	})
	lease := func(context.Context) (*capabilityport.HandoffLease, error) {
		return &capabilityport.HandoffLease{
			Deadline: time.Now().Add(20 * time.Second),
			Current:  func(context.Context) error { return nil },
		}, nil
	}
	current := handoffsvc.New(handoffsvc.Deps{
		Rights: task.HandoffRights{
			See:    true,
			Create: true,
		},
		Run:       run,
		Grants:    h,
		Revisions: h,
		Budget:    limits,
		Clock:     h,
		Deadlines: systemclock.System{},
		Slot: capabilityport.HandoffSlot{
			Client: task.ChatGPT,
			Access: &lent{
				admit:     taskapprovalpeer.New(computerapprovalpeer.New(h)).AdmitProject,
				read:      lease,
				write:     lease,
				published: func(context.Context) error { return nil },
				stopped:   envelope.StopOf,
			},
		},
	})
	t.Cleanup(func() { _ = run.Retire(context.Background()) })
	for _, project := range []string{"one", "two"} {
		h.binding = h.bound(project)
		made, err := current.CreateHandoff(context.Background(), handoffsvc.CreateHandoffCommand{
			OperationID:      "create-" + project,
			ProjectID:        handofffixture.ProjectID(h.binding),
			ExpectedRevision: revision,
			Message:          "do the work",
			DeadlineMillis:   deadlineMillis(),
		})
		if err != nil {
			t.Fatal(project, err)
		}
		h.tasks[project] = made.TaskID
	}

	server := connect.NewServer()
	handoffrpc.New(current).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, taskv1connect.HandoffServiceCatalogueProcedure, taskv1connect.HandoffServiceListProcedure,
		taskv1connect.HandoffServiceStatusProcedure, taskv1connect.HandoffServiceResultProcedure, taskv1connect.HandoffServiceOperationProcedure)
	if err != nil {
		t.Fatal(err)
	}
	h.methods = handoffrpc.Methods(opened, task.HandoffRights{See: true})[0]
	// The turn of "one" is seen to have ended, over the route of its project. The
	// route is that of "two" again, whose pending start a status looks for.
	saved := h.binding
	h.binding.ProjectID, h.binding.Project, h.binding.Writer = "one", h.roots["one"], h.roots["one"]
	if out := h.ask("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: h.tasks["one"]}); !strings.Contains(out, `"lifecycle":"completed"`) {
		t.Fatal(out)
	}
	h.binding = saved
	return h
}

func deadlineMillis() string {
	return strconv.FormatInt(time.Now().Add(15*time.Second).UnixMilli(), 10)
}

// ask answers the whole outcome of one call, byte for byte.
func (h *host) ask(method string, body any) string {
	h.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	h.answers = 0
	out, err := h.methods[method].Handle(context.Background(), envelope.Request{
		RequestID: "request",
		Body:      raw,
	})
	if err != nil {
		h.t.Fatal(method, err)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(encoded)
}

func (h *host) reads(taskID, operationID string) map[string]string {
	return map[string]string{
		"status": h.ask("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: taskID}),
		"result": h.ask("task.handoff.result", wire.TaskHandoffResultRequest{
			TaskId:     taskID,
			DispatchId: operationID,
		}),
		"operation": h.ask("task.handoff.operation", wire.TaskHandoffOperationRequest{OperationId: operationID}),
	}
}

// A task whose row is refused answers byte for byte as an ID that never was.
func TestARefusedTaskReadsAsOneThatNeverWas(t *testing.T) {
	h := hosted(t)
	refusals := map[string]func(project string) (restore func()){
		"deleted repository": func(project string) func() {
			path := h.roots[project].Path
			move(t, path, path+".gone")
			return func() { move(t, path+".gone", path) }
		},
		"changed common directory": func(project string) func() {
			path, moved := h.roots[project].Path, h.workspace+"/moved-"+project
			move(t, path+"/.git", moved)
			admin := moved + "/worktrees/it"
			write(t, map[string]string{
				path + "/.git":       "gitdir: " + admin + "\n",
				admin + "/HEAD":      "ref: refs/heads/main\n",
				admin + "/commondir": "../..\n",
				admin + "/gitdir":    path + "/.git\n",
			})
			return func() {
				if err := os.Remove(path + "/.git"); err != nil {
					t.Fatal(err)
				}
				move(t, moved, path+"/.git")
			}
		},
		"another common directory in Computer": func(string) func() {
			h.renamed = true
			return func() { h.renamed = false }
		},
		"excluded before the read": func(string) func() {
			h.excluded = true
			return func() { h.excluded = false }
		},
		"not published before the read": func(string) func() {
			gone := h.grant
			gone.Workspaces = nil
			h.publish(gone)
			return func() { h.publish(h.grant) }
		},
		"excluded during the read": func(string) func() {
			h.after = 1
			return func() { h.after = 0 }
		},
	}
	for _, fenced := range []bool{false, true} {
		h.fenced.Store(fenced)
		never := h.reads("t-000000000000000000000000", "never")
		code := `"TASK_NOT_FOUND"`
		if fenced {
			code = `"TASK_OUTCOME_UNKNOWN"`
		}
		for read, out := range never {
			if !strings.Contains(out, code) {
				t.Fatal(fenced, read, out)
			}
		}
		for project, operation := range map[string]string{
			"one": "create-one",
			"two": "create-two",
		} {
			for name, refuse := range refusals {
				restore := refuse(project)
				for read, out := range h.reads(h.tasks[project], operation) {
					if out != never[read] {
						t.Error(fenced, project, name, read, out)
					}
				}
				restore()
			}
		}
	}
	h.fenced.Store(false)
	// A publication that cannot be asked stays unavailable.
	h.absent = true
	for read, out := range h.reads(h.tasks["one"], "create-one") {
		if !strings.Contains(out, `"TASK_UNAVAILABLE"`) {
			t.Error(read, out)
		}
	}
	h.absent = false
	refusals["deleted repository"]("one")
	if out := h.ask("task.handoff.list", wire.TaskHandoffListRequest{}); !strings.Contains(out, h.tasks["two"]) || strings.Contains(out, h.tasks["one"]) {
		t.Fatal(out)
	}
}

func move(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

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

// idleOwner is an owner that has nothing to end.
type idleOwner struct{}

func (idleOwner) Close(context.Context) error { return nil }

var idle idleOwner

type joined struct{}

func (joined) Bound() bool {
	return true
}

type concealedOpener func(func()) (capabilityport.HandoffParts, error)

func (f concealedOpener) Open(launched func()) (capabilityport.HandoffParts, error) {
	return f(launched)
}

type concealedRetirement func(context.Context, func(context.Context) bool) error

func (f concealedRetirement) Retire(ctx context.Context, join func(context.Context) bool) error {
	return f(ctx, join)
}
