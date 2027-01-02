package mutation

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// Byte store only. No New/native storage, real files, profiles or processes.
// Visibility and durable acknowledgement are deliberately separate fault points.
type memory struct {
	files              map[string][]byte
	reads              int
	creates            int
	replaces           int
	checks             int
	closes             int
	createErr          error
	replaceErr         error
	readErr            error
	checkErr           error
	closeErr           error
	visibleBeforeError bool
	afterCreate        func()
	afterReplace       func()
	afterRead          func()
	crossed            bool
}

func fixture() (*Repo, *memory, *mutation.State) {
	m := &memory{files: make(map[string][]byte)}
	b := mutation.Binding{
		Identity: mutation.Identity{
			OperationID:   "op",
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        "task",
			TaskEpoch:     7,
			ParticipantID: "participant",
		},
		WorkspaceID:   "work",
		RequestDigest: strings.Repeat("a", 64),
	}
	s, err := mutation.NewPrepared(b)
	if err != nil {
		panic(err)
	}
	return newRepository(m), m, s
}

func (m *memory) Check() error {
	m.checks++
	return m.checkErr
}

// keys: this double lists nothing; historyMemory does.
func (m *memory) Read(key string) ([]byte, error) {
	m.reads++
	v := bytes.Clone(m.files[key])
	if m.afterRead != nil {
		m.afterRead()
	}
	return v, m.readErr
}

func (m *memory) Create(key string, raw []byte) error {
	m.creates++
	if _, ok := m.files[key]; ok {
		return fault.ErrExists
	}
	if m.createErr == nil || m.visibleBeforeError {
		m.files[key] = bytes.Clone(raw)
	}
	if m.crossed {
		m.files[key] = []byte("crossed")
	}
	if m.afterCreate != nil {
		m.afterCreate()
	}
	return m.createErr
}

func (m *memory) Replace(key string, raw, previous []byte) error {
	m.replaces++
	if !bytes.Equal(m.files[key], previous) {
		return errors.New("crossed preimage")
	}
	if m.replaceErr == nil || m.visibleBeforeError {
		m.files[key] = bytes.Clone(raw)
	}
	if m.afterReplace != nil {
		m.afterReplace()
	}
	return m.replaceErr
}

func (m *memory) Close() error {
	m.closes++
	return m.closeErr
}

func completed(t *testing.T, s *mutation.State) *mutation.State {
	t.Helper()
	r, err := s.Complete(mutation.Receipt{
		Operation:    mutation.WriteKind,
		RelativePath: "file.md",
		Bytes:        12,
		AfterSHA256:  strings.Repeat("b", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func code(t *testing.T, err error, want string) {
	t.Helper()
	var f *fault.Failure
	if !errors.As(err, &f) || f.Code != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

func admitted(t *testing.T, r *Repo, s *mutation.State) {
	t.Helper()
	a, err := r.AdmitMutation(context.Background(), s)
	if err != nil || a.Status != repoport.MutationAdmitted || a.Record == nil || a.Record.Binding() != s.Binding() {
		t.Fatalf("admit: %#v %v", a, err)
	}
}

func TestFreshExistingSaveAndReadOnlyLoad(t *testing.T) {
	r, m, s := fixture()
	ctx := context.Background()
	before := m.creates + m.replaces
	got, err := r.LoadMutation(ctx, s.Binding().Identity)
	if err != nil || got != nil || m.creates+m.replaces != before {
		t.Fatal("missing Load performed effects")
	}
	admitted(t, r, s)
	a, err := r.AdmitMutation(ctx, s)
	if err != nil || a.Status != repoport.MutationExisting || m.creates != 1 {
		t.Fatal("duplicate permits execution")
	}
	changed := s.Binding()
	changed.RequestDigest = strings.Repeat("c", 64)
	changed.WorkspaceID = "other"
	other, _ := mutation.NewPrepared(changed)
	a, err = r.AdmitMutation(ctx, other)
	if err != nil || a.Status != repoport.MutationExisting || a.Record.Binding() != s.Binding() || m.creates != 1 {
		t.Fatal("same key overwritten")
	}
	final := completed(t, s)
	if err = r.SaveMutation(ctx, final); err != nil {
		t.Fatal(err)
	}
	if err = r.SaveMutation(ctx, final); err != nil || m.replaces != 1 {
		t.Fatal("same terminal Save wrote again")
	}
	got, err = r.LoadMutation(ctx, s.Binding().Identity)
	if err != nil || got.Phase() != mutation.Completed || got.Receipt().AfterSHA256 != final.Receipt().AfterSHA256 {
		t.Fatal("terminal lost")
	}
	h := "changed"
	clone := got.Receipt()
	clone.BeforeSHA256 = &h
	got, err = r.LoadMutation(ctx, s.Binding().Identity)
	if err != nil || got.Receipt().BeforeSHA256 != nil {
		t.Fatal("Load aliased storage")
	}
	a, err = r.AdmitMutation(ctx, s)
	if err != nil || a.Status != repoport.MutationExisting || a.Record.Phase() != mutation.Completed || m.creates != 1 {
		t.Fatal("completed was reopened")
	}
}

func TestReadErrorIsNotAbsenceAndCloseRetainsFailure(t *testing.T) {
	r, m, s := fixture()
	m.readErr = errors.New("permission")
	got, err := r.LoadMutation(context.Background(), s.Binding().Identity)
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if got != nil || m.creates != 0 {
		t.Fatal("failed read became absence")
	}
	m.closeErr = errors.New("close failed")
	code(t, r.Close(), "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	code(t, r.Close(), "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if m.closes != 1 {
		t.Fatal("Close repeated")
	}
	_, err = r.LoadMutation(context.Background(), s.Binding().Identity)
	code(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
}

// Actual Computer app + repository, with labelled injected clock/lease/storage
// and native receipt. This proves no native filesystem or current-owner admission.
type cpuLease struct {
	binding     authority.Binding
	deadline    time.Time
	participant authority.Participant
	approval    authority.Approval
	inside      bool
}

func (l *cpuLease) Binding() authority.Binding { return l.binding }

func (l *cpuLease) Deadline() time.Time { return l.deadline }

func (l *cpuLease) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	if id != l.binding.ParticipantID {
		return errors.New("crossed CPU fixture")
	}
	p, a := l.participant.Clone(), l.approval.Clone()
	l.inside = true
	defer func() { l.inside = false }()
	return inspect(authority.Snapshot{
		Participant: &p,
		Approval:    &a,
	})
}

type cpuNative struct {
	lease *cpuLease
	calls int
}

func (n *cpuNative) Mutate(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
	if n.lease.inside {
		panic("native receipt fixture inside owner callback")
	}
	n.calls++
	if err := r.BeforePublish(ctx); err != nil {
		return nil, err
	}
	// The hash is that of the text "new", which the tests write.
	return &mutation.Receipt{
		Operation:    "write",
		RelativePath: r.Operation.Path(),
		Bytes:        3,
		AfterSHA256:  "11507a0e2f5e69d5dfa40a62a1bd7b6ee57e6bcd85c67c9b8431b36fff21c437",
	}, nil
}

func appFixture(t *testing.T) (func() (*mutation.ConnectorOutcome, error), func() func() (*mutation.ConnectorOutcome, error), *Repo, *memory, *cpuNative) {
	t.Helper()
	r, m, s := fixture()
	id := s.Binding().Identity
	now := time.Unix(1700000000, 0)
	watch := fake.Clock{At: now}
	binding := authority.Binding{
		Identity: authority.Identity{
			OwnerID:   id.OwnerID,
			SessionID: id.SessionID,
			TaskID:    id.TaskID,
			TaskEpoch: id.TaskEpoch,
		},
		ParticipantID: id.ParticipantID,
		TurnID:        "turn",
	}
	policy := authority.Policy{
		ExpiresAt: now.Add(15 * time.Second),
		Workspaces: []authority.Scope{{
			WorkspaceID: "work",
			Root:        "/work",
			Mode:        authority.Subtree,
			Access:      authority.WriteAccess,
		}},
		Capabilities: []authority.Capability{authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
	}
	lease := &cpuLease{
		binding:  binding,
		deadline: policy.ExpiresAt,
		participant: authority.Participant{
			ParticipantID:     id.ParticipantID,
			Role:              authority.Main,
			MutationOwnership: authority.TaskOwnership,
			Grant: authority.Grant{
				Identity:           binding.Identity,
				AuthorityID:        "grant",
				ComputerID:         "computer",
				ComputerGeneration: 7,
				Policy:             policy,
			},
		},
		approval: authority.Approval{
			OwnerID:    id.OwnerID,
			ComputerID: "computer",
			Generation: 7,
			ExpiresAt:  now.Add(time.Hour),
			Workspaces: []authority.ApprovedWorkspace{{
				WorkspaceID: "work",
				Root:        "/work",
				Access:      authority.WriteAccess,
				RootIdentity: authority.RootIdentity{
					Device: "7",
					Inode:  "2",
				},
			}},
			Capabilities: []authority.Capability{authority.Write},
		},
	}
	native := &cpuNative{lease: lease}
	selected := mutation.Selection{
		Owner: mutation.Owner{
			OperationID: id.OperationID,
			OwnerID:     id.OwnerID,
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		Origin: mutation.ConnectorOrigin{
			Client:              identity.ChatGPT,
			BuildID:             "build",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: 1,
			SessionID:           id.SessionID,
			TaskID:              id.TaskID,
			TaskEpoch:           id.TaskEpoch,
			ParticipantID:       id.ParticipantID,
			TurnID:              "turn",
			CallID:              "call",
			Generation:          90,
			Operation:           mutation.WriteKind,
		},
	}
	engine := mutationcap.New(mutationcap.Deps{
		Writes: capabilityport.MutationOwners{
			Repository: struct {
				repoport.MutationRepository
				repoport.ProcessJournal
			}{MutationRepository: r},
			Native:   native,
			Digester: filesystemclient.Digester{},
		},
		Gate:  computerfixture.Gate(func() gate.Gate { return &sync.Mutex{} }),
		Clock: computerfixture.Clock(func() clock.Clock { return watch }),
	})
	edit, err := folder.NewEdit("work", mutation.Write{
		RelativePath: "note.md",
		Content:      "new",
	})
	if err != nil {
		t.Fatal(err)
	}
	// restart is another engine of the same attempt over the same journal.
	restart := func() func() (*mutation.ConnectorOutcome, error) {
		attempt, err := engine.Attempt(capabilityport.AttemptParams{
			Selected: selected,
			Lease:    lease,
		})
		if err != nil {
			t.Fatal(err)
		}
		return func() (*mutation.ConnectorOutcome, error) { return attempt.Execute(context.Background(), edit) }
	}
	return restart(), restart, r, m, native
}

func TestAppRetainsKnownCompletionAfterLostSaveAck(t *testing.T) {
	for _, visible := range []bool{false, true} {
		execute, restart, _, m, native := appFixture(t)
		m.replaceErr = errors.New("lost save ack")
		m.visibleBeforeError = visible
		result, err := execute()
		if err != nil || result.Phase != "completed" || result.Publication != "memory_only" || native.calls != 1 || m.creates != 1 || m.replaces != 1 {
			t.Fatalf("known fact lost: %#v %v", result, err)
		}
		read, err := execute()
		if err != nil || read.Phase != "completed" || read.Publication != "memory_only" || native.calls != 1 || m.replaces != 1 {
			t.Fatal("memory result replayed native/save", err)
		}
		observer := restart()
		if _, err = observer(); err == nil || native.calls != 1 || m.creates != 1 || m.replaces != 1 {
			t.Fatal("fenced writer granted new execution")
		}
	}
}

func TestAppLostAdmissionAckNeverDispatchesOrReadmits(t *testing.T) {
	execute, _, _, m, native := appFixture(t)
	m.createErr = errors.New("lost admit ack")
	m.visibleBeforeError = true
	for range 2 {
		result, err := execute()
		if err == nil || result != nil || native.calls != 0 || m.creates != 1 {
			t.Fatal("uncertain admission dispatched/replayed")
		}
	}
}

func TestAppKnownDurableResultSurvivesInjectedSuccessorWithoutEffects(t *testing.T) {
	execute, restart, _, m, native := appFixture(t)
	result, err := execute()
	if err != nil || result.Phase != "completed" || result.Publication != "durable" {
		t.Fatal(err)
	}
	observer := restart()
	result, err = observer()
	if err != nil || result.Phase != "completed" || native.calls != 1 || m.creates != 1 || m.replaces != 1 {
		t.Fatal("existing terminal redispatched", err)
	}
}

// fixture uses injected memory storage only; no native constructor or effects.
func connectorV3Fixture(t *testing.T) (*Repo, *memory, *mutation.State) {
	t.Helper()
	r, m, _ := fixture()
	b := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeConnector,
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "file.md",
		RequestDigest:      strings.Repeat("a", 64),
		Connector: mutation.ConnectorOrigin{
			Client:              identity.ChatGPT,
			BuildID:             "build",
			BackendGeneration:   "backend",
			RuntimeID:           "runtime",
			ConnectorGeneration: 2,
			SessionID:           "session",
			TaskID:              "task",
			ParticipantID:       "participant",
			TurnID:              "turn",
			CallID:              "call",
			TaskEpoch:           3,
			Generation:          4,
			Operation:           mutation.WriteKind,
		},
	}
	s, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	return r, m, s
}

// The codes a record may hold for release 0.5.34, copied from that tag:
// git show v0.5.34:modules/computer/domain/mutation/failure.go
var previousReleaseCodes = []string{
	"WORKSPACE_INVALID_REQUEST", "WORKSPACE_POLICY_TOO_LARGE", "WORKSPACE_MUTATION_CANCELLED", "WORKSPACE_HELPER_UNTRUSTED",
	"WORKSPACE_INTERPRETER_UNTRUSTED", "WORKSPACE_PATH_REFUSED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_NOT_FOUND",
	"WORKSPACE_NOT_A_FILE", "WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_MUTATION_CONFLICT", "WORKSPACE_NOT_TEXT",
	"WORKSPACE_EDIT_NO_MATCH", "WORKSPACE_EDIT_NOT_UNIQUE", "WORKSPACE_EDIT_OVERLAP", "WORKSPACE_HELPER_FAILED",
	"WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
	"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "COMPUTER_PARTICIPANT_NOT_FOUND", "COMPUTER_APPROVAL_NOT_FOUND",
	"AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED",
	"AUTHORITY_INFLATION_DENIED", "AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED", "AUTHORITY_NETWORK_DENIED",
	"AUTHORITY_COMMAND_DENIED", "AUTHORITY_MUTATION_OWNERSHIP_DENIED",
}

// journals are the three record formats an edit is journaled in.
func journals(t *testing.T) map[string]func() (*Repo, *memory, *mutation.State) {
	return map[string]func() (*Repo, *memory, *mutation.State){
		"task":      fixture,
		"owner":     func() (*Repo, *memory, *mutation.State) { return ownerFixture(t) },
		"connector": func() (*Repo, *memory, *mutation.State) { return connectorV3Fixture(t) },
	}
}

func ownerFixture(t *testing.T) (*Repo, *memory, *mutation.State) {
	t.Helper()
	r, m, _ := fixture()
	b := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		ComputerGeneration: 7,
		WorkspaceID:        "work",
		RelativePath:       "file.md",
		RequestDigest:      strings.Repeat("a", 64),
	}
	s, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	return r, m, s
}

func TestNewRefusesAnUnboundRootBeforeOpeningStorage(t *testing.T) {
	good := Root{
		Path:   "/bound/root",
		Device: 1,
		Inode:  2,
	}
	if !validRoot(good) {
		t.Fatal("canonical bound root refused")
	}
	for name, change := range map[string]func(*Root){
		"relative":  func(r *Root) { r.Path = "bound" },
		"slash":     func(r *Root) { r.Path = "/" },
		"unclean":   func(r *Root) { r.Path = "/bound/../root" },
		"control":   func(r *Root) { r.Path = "/bound\nroot" },
		"no device": func(r *Root) { r.Device = 0 },
		"no inode":  func(r *Root) { r.Inode = 0 },
	} {
		root := good
		change(&root)
		if validRoot(root) {
			t.Error(name, "accepted")
		}
		if repository, err := New(context.Background(), root); repository != nil || err == nil {
			t.Error(name, "opened")
		}
	}
}

func TestRootOfNamesEveryFieldOfTheComputerRoot(t *testing.T) {
	root := RootOf(profile.Root{
		Path:      "/computer",
		ProfileID: "profile",
		Device:    41,
		Inode:     43,
		OwnerUID:  507,
	})
	if root != (Root{
		Path:     "/computer",
		Device:   41,
		Inode:    43,
		OwnerUID: 507,
	}) {
		t.Fatalf("computer root = %+v", root)
	}
}
