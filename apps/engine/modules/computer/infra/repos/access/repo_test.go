package access

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// These fixtures use real, disposable native state/filesystem/processes. The
// clock and the post-publication fsync error are controlled; no installed
// settings, owner consent, provider conversation or shipping route is proved.
type stateClock struct {
	ms atomic.Int64
}

func (c *stateClock) Now() time.Time {
	return time.UnixMilli(c.ms.Load())
}
func newClock() *stateClock {
	c := &stateClock{}
	c.ms.Store(1700000000000)
	return c
}

var testBinding = Binding{
	ProfileID:  "disposable-profile",
	OwnerID:    "owner",
	ComputerID: "computer",
}

type stateFixture struct {
	store       *Repo
	clock       *stateClock
	root        string
	workspace   string
	home        string
	approval    authority.Approval
	admission   authority.Admission
	participant authority.ParticipantAdmission
}

// Open opens the existing store, as OpenMode does for every mode but "create".
func Open(root string, binding Binding, now clock.Clock) (*Repo, error) {
	return OpenMode(context.Background(), "open", root, binding, now)
}

func fixtureState(t *testing.T) stateFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := stateFixture{
		clock:     newClock(),
		root:      filepath.Join(base, "state"),
		workspace: filepath.Join(base, "workspace"),
		home:      filepath.Join(base, "home"),
	}
	for _, dir := range []string{f.root, f.workspace, f.home} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(f.workspace, "README.md"), []byte("disposable Brain/code read\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err = unix.Stat(f.workspace, &st); err != nil {
		t.Fatal(err)
	}
	f.approval = authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        f.workspace,
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: fmt.Sprint(st.Dev),
				Inode:  fmt.Sprint(st.Ino),
			},
		}},
		Capabilities: []authority.Capability{authority.Read, authority.List},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    f.clock.Now().Add(time.Hour),
	}
	f.admission = authority.Admission{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 7,
		},
		AuthorityID:        "authority",
		ComputerID:         "computer",
		ComputerGeneration: 3,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        f.workspace,
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Read, authority.List},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    f.clock.Now().Add(time.Minute),
		},
	}
	f.participant = authority.ParticipantAdmission{
		ParticipantID:     "main",
		Role:              authority.Main,
		MutationOwnership: authority.NoOwnership,
	}
	f.store, err = Create(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.store.Close() })
	return f
}
func status(t *testing.T, s *Repo) Status {
	t.Helper()
	v, err := s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func approve(t *testing.T, f stateFixture) {
	t.Helper()
	if err := f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
		Revision: status(t, f.store).Revision,
		Approval: f.approval,
	}); err != nil {
		t.Fatal(err)
	}
}
func admit(t *testing.T, f stateFixture) *authority.Participant {
	t.Helper()
	p, err := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    status(t, f.store).Revision,
		Admission:   f.admission,
		Participant: f.participant,
	})
	if err != nil || p == nil {
		t.Fatalf("admit: %v", err)
	}
	return p
}
func failCode(t *testing.T, err error, code string) {
	t.Helper()
	var f *domain.AuthorityFailure
	if !errors.As(err, &f) || f.Code != code || f.Retry != "never" {
		t.Fatalf("want %s/never, got %v", code, err)
	}
}
func snapshot(t *testing.T, s *Repo, id string) authority.Snapshot {
	t.Helper()
	var out authority.Snapshot
	err := s.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect:       func(v authority.Snapshot) error { out = v; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func restored(t *testing.T, f stateFixture) *Repo {
	t.Helper()
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func TestPrivateStoreStartsEmptyAndRestoresExactBoundIdentity(t *testing.T) {
	f := fixtureState(t)
	if v := status(t, f.store); v.Revision != 0 || v.Generation != 0 || v.ApprovalPresent {
		t.Fatalf("fabricated default: %#v", v)
	}
	if v := snapshot(t, f.store, "main"); v.Participant != nil || v.Approval != nil {
		t.Fatal("empty state fabricated authority")
	}
	_, err := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    0,
		Admission:   f.admission,
		Participant: f.participant,
	})
	failCode(t, err, "COMPUTER_APPROVAL_NOT_FOUND")
	approve(t, f)
	p := admit(t, f)
	if _, err = Open(f.root, testBinding, f.clock); err == nil {
		t.Fatal("second backend acquired native ownership")
	}
	s := restored(t, f)
	if v := status(t, s); v.Revision != 2 || v.Generation != 3 || !v.ApprovalPresent {
		t.Fatalf("lost durable state: %#v", v)
	}
	v := snapshot(t, s, "main")
	if v.Participant == nil || v.Participant.Grant.AuthorityID != p.Grant.AuthorityID || v.Approval == nil {
		t.Fatal("restore lost participant/approval")
	}
	s.Close()
	for _, b := range []Binding{{"other-profile", "owner", "computer"}, {"disposable-profile", "other-owner", "computer"}, {"disposable-profile", "owner", "other-computer"}} {
		if _, err = Open(f.root, b, f.clock); err == nil {
			t.Fatal("restored crossed profile/owner/computer binding")
		}
	}
	if _, err = Create(f.root, testBinding, f.clock); err == nil {
		t.Fatal("Create replaced existing authority")
	}
	// The first snapshot alone, as a core published it that still ran when the
	// desktop chose to create, is what this create would publish.
	untouched := privateAccessRoot(t)
	first, err := Create(untouched, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	published, err := os.Stat(filepath.Join(untouched, stateName))
	if err != nil {
		t.Fatal(err)
	}
	again, err := Create(untouched, testBinding, f.clock)
	if err != nil {
		t.Fatal("Create refused its own first snapshot:", err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	if kept, err := os.Stat(filepath.Join(untouched, stateName)); err != nil || !os.SameFile(published, kept) {
		t.Fatal("Create replaced the snapshot", err)
	}
	if _, err := Create(untouched, Binding{"other-profile", "owner", "computer"}, f.clock); err == nil {
		t.Fatal("Create took the first snapshot of another binding")
	}
	if _, err = Open(filepath.Join(f.home, "missing"), testBinding, f.clock); err == nil {
		t.Fatal("missing store became default consent")
	}
}

func TestTrustedAdmissionCannotBroadenOwnerPolicyOrRebindParticipant(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	for _, change := range []func(*authority.Admission){func(v *authority.Admission) { v.Capabilities = append(v.Capabilities, authority.Shell) }, func(v *authority.Admission) { v.Workspaces[0].Root = f.home }, func(v *authority.Admission) { v.ExpiresAt = f.approval.ExpiresAt.Add(time.Millisecond) }, func(v *authority.Admission) { v.Network = authority.ApprovedNetwork }} {
		a := f.admission
		a.Policy = f.admission.Policy
		a.Workspaces = append([]authority.Scope(nil), f.admission.Workspaces...)
		a.Capabilities = append([]authority.Capability(nil), f.admission.Capabilities...)
		change(&a)
		p, err := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
			Revision:    1,
			Admission:   a,
			Participant: f.participant,
		})
		if p != nil {
			t.Fatal("returned inflated participant")
		}
		failCode(t, err, "AUTHORITY_INFLATION_DENIED")
	}
	p := admit(t, f)
	p.Grant.Workspaces[0].Root = f.home
	p.Grant.Capabilities[0] = authority.Shell
	v := snapshot(t, f.store, "main")
	if v.Participant.Grant.Workspaces[0].Root != f.workspace || v.Participant.Grant.Capabilities[0] != authority.Read {
		t.Fatal("return value aliased owner state")
	}
	s := restored(t, f)
	// Exact repeated admission observes the existing immutable participant. It
	// performs no persistence and does not change revision or expiry.
	p, err := s.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    2,
		Admission:   f.admission,
		Participant: f.participant,
	})
	if err != nil || p == nil || status(t, s).Revision != 2 {
		t.Fatalf("duplicate not observational: %v", err)
	}
	changed := f.participant
	changed.Role = authority.Agent
	_, err = s.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    2,
		Admission:   f.admission,
		Participant: changed,
	})
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
}

func TestConcurrentStaleRevisionCannotLoseRevocation(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	start, done := make(chan struct{}), make(chan error, 2)
	for range 2 {
		go func() { <-start; done <- f.store.RevokeApproval(context.Background(), 2) }()
	}
	close(start)
	good, bad := 0, 0
	for range 2 {
		err := <-done
		if err == nil {
			good++
		} else {
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			bad++
		}
	}
	if good != 1 || bad != 1 || status(t, f.store).ApprovalPresent {
		t.Fatal("lost or repeated authority mutation")
	}
}

func TestRestoreRejectsClosedSchemaCorruptionAndPreservesLosslessCounters(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	raw, err := encodeState(testBinding, f.store.current)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"schema":1`, `"schema":2`, 1),
		strings.Replace(string(raw), `"schema":1`, `"schema":1,"unknown":true`, 1),
		strings.Replace(string(raw), `"schema":1`, `"schema":1,"schema":1`, 1),
		strings.Replace(string(raw), `"schema":1`, `"Schema":1`, 1),
		strings.Replace(string(raw), `"taskEpoch":"7"`, `"taskEpoch":"07"`, 1),
		strings.Replace(string(raw), `"mode":"subtree"`, `"mode":"anything"`, 1),
		strings.Replace(string(raw), `"role":"main"`, `"role":"root"`, 1),
		string(raw) + "{}",
	} {
		if _, err = decodeState(testBinding, []byte(bad)); err == nil {
			t.Fatal("invalid document became trusted authority")
		}
		if err = os.WriteFile(filepath.Join(f.root, stateName), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = Open(f.root, testBinding, f.clock); err == nil {
			t.Fatal("native restore trusted corrupt document")
		}
	}
	n := f.store.current
	n.Revision = uint64(1)<<63 + 1
	n.Generation = uint64(1)<<63 + 2
	a := approval(*n.Approval)
	a.Generation = n.Generation
	n.Approval = &a
	p := n.Participants["main"]
	p.Value = participant(p.Value)
	p.Value.Grant.TaskEpoch = uint64(1)<<63 + 3
	p.Value.Grant.ComputerGeneration = n.Generation
	n.Participants = map[string]retainedParticipant{"main": p}
	raw, err = encodeState(testBinding, n)
	if err != nil {
		t.Fatal(err)
	}
	out, err := decodeState(testBinding, raw)
	if err != nil || out.Revision != n.Revision || out.Generation != n.Generation || out.Participants["main"].Value.Grant.TaskEpoch != p.Value.Grant.TaskEpoch {
		t.Fatalf("lossy counter: %v", err)
	}
}

type observedWorkspace struct {
	clientport.Workspace
	after func()
}

func (w observedWorkspace) Read(ctx context.Context, r clientport.ReadParams) (*clientport.ReadResult, error) {
	v, err := w.Workspace.Read(ctx, r)
	if err == nil && w.after != nil {
		w.after()
	}
	return v, err
}

// storeLease is the durable owner as the lease of one read.
type storeLease struct {
	*Repo
}

func (storeLease) Binding() authority.Binding {
	return authority.Binding{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 7,
		},
		ParticipantID: "main",
		TurnID:        "turn",
	}
}
func storeRead(t *testing.T, ctx context.Context, f stateFixture, s *Repo, native clientport.Workspace) (*workspacesvc.ReadFileResult, error) {
	t.Helper()
	route := &workspacefixture.Route{
		Files:  native,
		Access: storeLease{s},
	}
	svc := workspacesvc.New(workspacesvc.Deps{
		Clock: f.clock,
		Route: computerfixture.Route(route.Current),
	})
	return svc.ReadFile(ctx, workspacesvc.ReadFileQuery{
		WorkspaceID:  "work",
		RelativePath: "README.md",
	})
}
func TestRealFilesystemReadRechecksDurableOwnerBeforeDisclosureAndRestart(t *testing.T) {
	for _, kind := range []string{"unchanged", "approval-revoke", "participant-revoke", "generation", "expired", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			admit(t, f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			native := observedWorkspace{
				Workspace: filesystemclient.New(f.home),
				after: func() {
					var err error
					switch kind {
					case "approval-revoke":
						err = f.store.RevokeApproval(context.Background(), 2)
					case "participant-revoke":
						err = f.store.RevokeParticipant(context.Background(), "main")
					case "generation":
						a := approval(f.approval)
						a.Generation++
						err = f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
							Revision: 2,
							Approval: a,
						})
					case "expired":
						f.clock.ms.Add(int64(2 * time.Minute / time.Millisecond))
					case "cancelled":
						cancel()
					}
					if err != nil {
						t.Fatal(err)
					}
				},
			}
			response, err := storeRead(t, ctx, f, f.store, native)
			if kind == "unchanged" {
				if err != nil || response == nil || response.Text != "disposable Brain/code read\n" {
					t.Fatalf("real read: %v", err)
				}
				return
			}
			if response != nil {
				t.Fatal("revoked/expired/cancelled native bytes disclosed")
			}
			want := map[string]string{
				"approval-revoke":    "COMPUTER_APPROVAL_NOT_FOUND",
				"participant-revoke": "COMPUTER_PARTICIPANT_NOT_FOUND",
				"generation":         "AUTHORITY_COMPUTER_MISMATCH",
				"expired":            "AUTHORITY_EXPIRED",
				"cancelled":          "WORKSPACE_REQUEST_CANCELLED",
			}[kind]
			failCode(t, err, want)
			s := restored(t, f)
			if kind != "cancelled" {
				response, err = storeRead(t, context.Background(), f, s, filesystemclient.New(f.home))
				if response != nil {
					t.Fatal("restart resurrected authority")
				}
				failCode(t, err, want)
			}
		})
	}
}
func TestNativeOwnerLockAcrossProcesses(t *testing.T) {
	if root := os.Getenv("FAROL_ACCESS_CHILD_ROOT"); root != "" {
		s, err := Open(root, testBinding, newClock())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("owned")
		if _, err = bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	f.store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeOwnerLockAcrossProcesses$")
	command.Env = []string{"FAROL_ACCESS_CHILD_ROOT=" + f.root, "PATH=/usr/bin:/bin"}
	out, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			command.Process.Kill()
			command.Wait()
		}
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "owned\n" {
		t.Fatalf("child ownership not witnessed: %v", err)
	}
	if _, err = Open(f.root, testBinding, f.clock); err == nil {
		t.Fatal("another backend bypassed native lifetime ownership")
	}
	if _, err = input.Write([]byte("close\n")); err != nil {
		t.Fatal(err)
	}
	input.Close()
	err = command.Wait()
	waited = true
	if err != nil || command.ProcessState.ExitCode() != 0 {
		t.Fatalf("owned child not terminal: %v", err)
	}
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestCreateRefusesUnsafePrivateDirectoryAndLock(t *testing.T) {
	for _, kind := range []string{"directory-mode", "root-symlink", "lock-mode", "lock-symlink", "lock-hardlink"} {
		t.Run(kind, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(base, "state")
			if err = os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			candidate := root
			switch kind {
			case "directory-mode":
				err = os.Chmod(root, 0755)
			case "root-symlink":
				candidate = filepath.Join(base, "alias")
				err = os.Symlink(root, candidate)
			case "lock-mode":
				err = os.WriteFile(filepath.Join(root, lockName), nil, 0644)
			case "lock-symlink":
				target := filepath.Join(base, "target")
				err = os.WriteFile(target, nil, 0600)
				if err == nil {
					err = os.Symlink(target, filepath.Join(root, lockName))
				}
			case "lock-hardlink":
				target := filepath.Join(base, "target")
				err = os.WriteFile(target, nil, 0600)
				if err == nil {
					err = os.Link(target, filepath.Join(root, lockName))
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			s, err := Create(candidate, testBinding, newClock())
			if s != nil {
				s.Close()
				t.Fatal("unsafe authority owner acquired")
			}
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			if _, err = os.Lstat(filepath.Join(root, stateName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unsafe source created authority state")
			}
		})
	}
}

func TestInvalidClockAndCancelledAdmissionDoNotPublish(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.store.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    1,
		Admission:   f.admission,
		Participant: f.participant,
	})
	failCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
	f.clock.ms.Store(-1)
	_, err = f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    1,
		Admission:   f.admission,
		Participant: f.participant,
	})
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	if v := status(t, f.store); v.Revision != 1 || snapshot(t, f.store, "main").Participant != nil {
		t.Fatal("invalid admission published effects")
	}
}

func TestCommitFailureKindKeepsAnUnknownOutcomeUnknown(t *testing.T) {
	cause := errors.New("unclassified native cause")
	if got := kernel.Of(&CommitFailure{cause: cause}); got != kernel.Refused {
		t.Fatalf("known commit failure classified %v, want Refused", got)
	}
	if got := kernel.Of(&CommitFailure{
		Unknown: true,
		cause:   cause,
	}); got != kernel.Unknown {
		t.Fatalf("outcome-unknown commit failure classified %v, want Unknown", got)
	}
	if got := kernel.Of(&CommitFailure{}); got != kernel.Refused {
		t.Fatalf("known commit failure without a cause classified %v, want Refused", got)
	}
	if got := (*CommitFailure)(nil).Kind(); got != kernel.Unknown {
		t.Fatalf("nil commit failure classified %v, want Unknown", got)
	}
}

func TestOpenModeCreatesOnlyForCreateAndNeverFallsBack(t *testing.T) {
	root, watch := privateAccessRoot(t), newClock()
	open := func(mode string) error {
		s, err := OpenMode(context.Background(), mode, root, testBinding, watch)
		if err != nil {
			if s != nil {
				t.Fatal(mode, "a refused mode kept a store")
			}
			return err
		}
		return s.Close()
	}
	if open("open") == nil || open("") == nil {
		t.Fatal("a missing store was created by opening it")
	}
	if err := open("create"); err != nil {
		t.Fatal(err)
	}
	// Its own first snapshot, and nothing else, is taken by another create.
	if err := open("create"); err != nil {
		t.Fatal("create refused what it would publish:", err)
	}
	f := fixtureState(t)
	approve(t, f)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	stands, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenMode(context.Background(), "create", f.root, testBinding, f.clock); err == nil {
		t.Fatal("create opened or replaced existing authority")
	}
	if now, err := os.ReadFile(filepath.Join(f.root, stateName)); err != nil || !bytes.Equal(now, stands) {
		t.Fatal("a refused create changed the store", err)
	}
	if err := open("open"); err != nil {
		t.Fatal(err)
	}
}

// A resume writes nothing and reads back only the exact live participant:
// many reconnects keep one durable record, which the predecessor still opens.
// Revoked, never-published, re-identified or re-sealed participants refuse.
func TestNativeConnectorJournalResumeReadsBackOneLiveParticipant(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.PublishConnector(context.Background(), connectorInput(f))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 300 {
		f.clock.ms.Add(time.Second.Milliseconds()) // time alone moves between reconnects
		input := connectorInput(f)
		input.Host.RuntimeID, input.TurnCorrelation = "runtime-next", "correlation-next"
		input.Admission.Policy.ExpiresAt = f.clock.Now().Add(time.Minute)
		out, err := r.ResumeConnector(context.Background(), input)
		if err != nil || out.OriginalPublished || out.Revision != p.Revision || !authority.SameParticipantCeiling(out.Participant, p.Participant) || !out.Participant.Grant.ExpiresAt.Equal(p.Participant.Grant.ExpiresAt) {
			t.Fatalf("resume %d: %+v %v", i, out, err)
		}
	}
	if status(t, f.store).Revision != p.Revision || len(f.store.current.Participants) != 1 {
		t.Fatal("resume wrote")
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
	for name, change := range map[string]func(*capabilityport.ConnectorLaunch){
		"identity":  func(v *capabilityport.ConnectorLaunch) { v.Admission.TaskEpoch++ },
		"authority": func(v *capabilityport.ConnectorLaunch) { v.Admission.AuthorityID = "other-authority" },
		"absent":    func(v *capabilityport.ConnectorLaunch) { v.Participant.ParticipantID = "never-published" },
		"ownership": func(v *capabilityport.ConnectorLaunch) { v.Participant.MutationOwnership = authority.TaskOwnership },
		"capability": func(v *capabilityport.ConnectorLaunch) {
			v.Admission.Policy.Capabilities = []authority.Capability{authority.List}
		},
		"approval": func(v *capabilityport.ConnectorLaunch) {
			v.Approval.Workspaces = append([]authority.ApprovedWorkspace(nil), v.Approval.Workspaces...)
			v.Approval.Workspaces[0].Root = "/other"
		},
		"profile": func(v *capabilityport.ConnectorLaunch) { v.Host.ProfileID = "different-profile" },
	} {
		input := connectorInput(f)
		change(&input)
		if out, err := r.ResumeConnector(context.Background(), input); err == nil || out.Participant.ParticipantID != "" {
			t.Fatal(name, "resumed", out)
		}
	}
	if err = r.WithdrawConnector(context.Background(), f.participant.ParticipantID); err != nil {
		t.Fatal(err)
	}
	revoked := status(t, f.store).Revision
	if out, err := r.ResumeConnector(context.Background(), connectorInput(f)); err == nil || out.Participant.ParticipantID != "" || status(t, f.store).Revision != revoked {
		t.Fatal("revoked participant resumed", out, err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused", err)
	}
}

// reopen ends the store's holder and opens the store for the next one.
func reopen(t *testing.T, f *stateFixture) {
	t.Helper()
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	f.store = store
	t.Cleanup(func() { store.Close() })
}

// newGrant is the owner of the connector's participant over the fixture's Store as it is now.
func newGrant(f stateFixture) (*grantcap.Capability, error) {
	store := f.store
	return grantcap.New(grantcap.Deps{
		Store:     NewPublication(func() Held { return store }),
		ProfileID: testBinding.ProfileID,
		Clock:     f.clock,
	})
}
