package access

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/tests/support/closeprobe"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// The names and stored marks of the files of a store, as they lie on disk.
const (
	stateName          = "computer-access.json"
	lockName           = "computer-access.lock"
	transitionName     = "computer-transition.json"
	journalMarker      = "J"
	stopLedgerName     = "computer-stop-prerequisite.json"
	stopWitnessName    = "computer-stop-prerequisite.present"
	stopWitnessPayload = "P\n"
	stopFirstName      = ".computer-stop-prerequisite-first.tmp"
)

// faulted opens the real disk with the native calls that faults holds at the
// time of each call.
func faulted(faults *disk.Operations) func(string) (*disk.Disk, error) {
	return func(root string) (*disk.Disk, error) {
		return disk.Open(context.Background(), root, disk.Operations{
			SyncDirectory: func(fd int) error { return faults.SyncDirectory(fd) },
			SyncSnapshot:  func(fd int) error { return faults.SyncSnapshot(fd) },
			PublishMark:   func(dir int, temporary, name string) error { return faults.PublishMark(dir, temporary, name) },
			CloseFD:       func(fd int) error { return faults.CloseFD(fd) },
			CloseFile:     func(file *os.File) error { return faults.CloseFile(file) },
		})
	}
}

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
	// faults holds the native calls of this fixture's first Store, so that a
	// test can lose a receipt.
	faults *disk.Operations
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
	native := disk.Native()
	f.faults = &native
	f.store, err = openWithDisk(f.root, testBinding, f.clock, true, faulted(f.faults))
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
	for _, b := range []Binding{{
		ProfileID:  "other-profile",
		OwnerID:    "owner",
		ComputerID: "computer",
	}, {
		ProfileID:  "disposable-profile",
		OwnerID:    "other-owner",
		ComputerID: "computer",
	}, {
		ProfileID:  "disposable-profile",
		OwnerID:    "owner",
		ComputerID: "other-computer",
	}} {
		if _, err = Open(f.root, b, f.clock); err == nil {
			t.Fatal("restored crossed profile/owner/computer binding")
		}
	}
	if _, err = Create(f.root, testBinding, f.clock); err == nil {
		t.Fatal("Create replaced existing authority")
	}
	// The first snapshot alone, as a core published it that still ran when the
	// desktop chose to create, is what this create would publish.
	untouched := closeprobe.PrivateRoot(t)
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
	if _, err := Create(untouched, Binding{
		ProfileID:  "other-profile",
		OwnerID:    "owner",
		ComputerID: "computer",
	}, f.clock); err == nil {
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
	raw, err := document.EncodeState(testBinding, f.store.current)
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
		if _, err = document.DecodeState(testBinding, []byte(bad)); err == nil {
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
	a := document.CopyApproval(*n.Approval)
	a.Generation = n.Generation
	n.Approval = &a
	p := n.Participants["main"]
	p.Value = document.CopyParticipant(p.Value)
	p.Value.Grant.TaskEpoch = uint64(1)<<63 + 3
	p.Value.Grant.ComputerGeneration = n.Generation
	n.Participants = map[string]document.RetainedParticipant{"main": p}
	raw, err = document.EncodeState(testBinding, n)
	if err != nil {
		t.Fatal(err)
	}
	out, err := document.DecodeState(testBinding, raw)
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
						a := document.CopyApproval(f.approval)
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

func TestOpenModeCreatesOnlyForCreateAndNeverFallsBack(t *testing.T) {
	root, watch := closeprobe.PrivateRoot(t), newClock()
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

// assertConsumed fails unless the Store closed each of its descriptors once and
// keeps the receipt of that close.
func assertConsumed(t *testing.T, d *disk.Disk, p *closeprobe.Probe, count int) {
	t.Helper()
	if len(p.FDs) != count {
		t.Fatal("did not consume each owned descriptor exactly once")
	}
	first := d.Close()
	if again := d.Close(); again != first || len(p.FDs) != count {
		t.Fatal("close retried an owner or changed its receipt")
	}
}

func TestConstructorRetainsPrimaryAndEveryCleanupCause(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("lost=%t", lost), func(t *testing.T) {
			f := fixtureState(t)
			if err := f.store.Close(); err != nil {
				t.Fatal("control close failed")
			}
			p := closeprobe.New(t)
			lockCause, dirCause := &closeprobe.Receipt{Owner: "lock"}, &closeprobe.Receipt{Owner: "directory"}
			if lost {
				p.FDCauses = []error{lockCause, dirCause}
			}
			primary := &os.PathError{
				Op:   "sync",
				Path: "private symbolic native diagnostic",
				Err:  unix.EIO,
			}
			var opened *disk.Disk
			factory := func(root string) (*disk.Disk, error) {
				operations := disk.Native()
				operations.CloseFD, operations.CloseFile = p.CloseFD, p.CloseFile
				operations.SyncSnapshot = func(int) error { return primary }
				d, err := disk.Open(context.Background(), root, operations)
				if err == nil {
					opened = d
				}
				return d, err
			}
			owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
			if owner != nil {
				owner.Close()
				t.Fatal("failed restore returned authority")
			}
			var native *os.PathError
			if !fault.OutcomeUnknown(err) || !errors.Is(err, primary) || !errors.Is(err, unix.EIO) || !errors.As(err, &native) || native != primary {
				t.Fatal("restore lost its primary cause or uncertainty")
			}
			if lost {
				var receipt *closeprobe.Receipt
				if !errors.Is(err, lockCause) || !errors.Is(err, dirCause) || !errors.As(err, &receipt) {
					t.Fatal("restore discarded one of its cleanup causes")
				}
			}
			closeprobe.SafeStoreError(t, err)
			assertConsumed(t, opened, p, 2)
			if p.FileCalls != 2 {
				t.Fatal("restore did not close its read and barrier owners once")
			}
		})
	}
}

func TestConstructorRejectsEveryLostFileCloseReceipt(t *testing.T) {
	for _, create := range []bool{false, true} {
		last := 3
		if create {
			last = 4
		}
		for failing := 0; failing <= last; failing++ {
			t.Run(fmt.Sprintf("create=%t/close=%d", create, failing), func(t *testing.T) {
				root := closeprobe.PrivateRoot(t)
				if !create {
					control, err := Create(root, testBinding, newClock())
					if err != nil {
						t.Fatal("valid create control failed")
					}
					if err := control.Close(); err != nil {
						t.Fatal("control close failed")
					}
				}
				p := closeprobe.New(t)
				cause := &closeprobe.Receipt{Owner: "snapshot"}
				p.FileFaultAt, p.FileCause = failing, cause
				var opened *disk.Disk
				factory := func(root string) (*disk.Disk, error) {
					operations := disk.Native()
					operations.CloseFD, operations.CloseFile = p.CloseFD, p.CloseFile
					d, err := disk.Open(context.Background(), root, operations)
					opened = d
					return d, err
				}
				owner, err := openWithDisk(root, testBinding, newClock(), create, factory)
				if failing == 0 {
					if err != nil || owner == nil || p.FileCalls != last {
						t.Fatal("valid constructor control failed")
					}
					if observed := status(t, owner); observed != (Status{}) {
						t.Fatal("control fabricated default authority")
					}
					if err := owner.Close(); err != nil {
						t.Fatal("valid owner close failed")
					}
				} else {
					if owner != nil {
						owner.Close()
						t.Fatal("lost file close receipt returned a usable owner")
					}
					if !errors.Is(err, cause) {
						t.Fatal("file close failure was not retained")
					}
					closeprobe.SafeStoreError(t, err)
					// The first receipt of a create is that of the private file, before
					// the store has its name: nothing was published, and a create
					// goes through afterwards.
					if create && failing == 1 {
						if fault.OutcomeUnknown(err) {
							t.Fatal("an unpublished store was reported as possibly published")
						}
						if _, statErr := os.Lstat(filepath.Join(root, stateName)); !errors.Is(statErr, os.ErrNotExist) {
							t.Fatal("a store took its name without a confirmed write")
						}
						assertConsumed(t, opened, p, 2)
						again, err := Create(root, testBinding, newClock())
						if err != nil {
							t.Fatal("create after a lost receipt failed")
						}
						if err := again.Close(); err != nil {
							t.Fatal("close after the second create failed")
						}
						return
					}
					unknownPublication := (!create && failing == 2) || (create && failing == 3)
					if fault.OutcomeUnknown(err) != unknownPublication {
						t.Fatal("cleanup uncertainty changed publication semantics")
					}
					wantCalls := failing
					if failing == last-1 {
						wantCalls = last
					}
					if p.FileCalls != wantCalls {
						t.Fatal("late barrier owner was not closed after nested read failure")
					}
				}
				assertConsumed(t, opened, p, 2)
				raw, readErr := os.ReadFile(filepath.Join(root, stateName))
				state, decodeErr := document.DecodeState(testBinding, raw)
				if readErr != nil || decodeErr != nil || state.Revision != 0 || state.Generation != 0 || state.Approval != nil || len(state.Participants) != 0 {
					t.Fatal("constructor failure changed canonical state or created approval")
				}
			})
		}
	}
}

func TestDecodeRefusalPreservesPrimaryBeforeConstructorCleanup(t *testing.T) {
	for _, raw := range []string{"{invalid", `{"schema":"invalid"}`} {
		f := fixtureState(t)
		if err := f.store.Close(); err != nil {
			t.Fatal("control close failed")
		}
		if err := os.WriteFile(filepath.Join(f.root, stateName), []byte(raw), 0600); err != nil {
			t.Fatal("corruption fixture failed")
		}
		p := closeprobe.New(t)
		cause := &closeprobe.Receipt{Owner: "directory"}
		p.FDCauses = []error{nil, cause}
		factory := func(root string) (*disk.Disk, error) {
			operations := disk.Native()
			operations.CloseFD, operations.CloseFile = p.CloseFD, p.CloseFile
			return disk.Open(context.Background(), root, operations)
		}
		owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
		if owner != nil {
			owner.Close()
			t.Fatal("invalid schema returned authority")
		}
		var syntax *json.SyntaxError
		var typed *json.UnmarshalTypeError
		if (!errors.As(err, &syntax) && !errors.As(err, &typed)) || !errors.Is(err, cause) {
			t.Fatal("decode failure or cleanup cause disappeared")
		}
		closeprobe.SafeStoreError(t, err)
	}
}

func TestPublicationRetainsCausesWithoutConflatingCleanup(t *testing.T) {
	for _, attempted := range []bool{false, true} {
		f := fixtureState(t)
		before, err := os.ReadFile(filepath.Join(f.root, stateName))
		if err != nil {
			t.Fatal("control read failed")
		}
		next := f.store.current
		next.Revision++
		cause := &os.PathError{
			Op:   "guard",
			Path: "private symbolic native diagnostic",
			Err:  unix.EIO,
		}
		err = f.store.commitWithPublication(context.Background(), next, func(publish func() error) error {
			if attempted {
				if err := publish(); err != nil {
					return err
				}
			}
			return cause
		})
		if !errors.Is(err, cause) || fault.OutcomeUnknown(err) != attempted || f.store.poisoned != attempted {
			t.Fatal("guard cause or original publication classification was lost")
		}
		closeprobe.SafeStoreError(t, err)
		after, readErr := os.ReadFile(filepath.Join(f.root, stateName))
		if readErr != nil || bytes.Equal(before, after) == attempted {
			t.Fatal("publication/refusal changed visible bytes incorrectly")
		}
	}
}

func TestPublicationFileCloseFailuresKeepOriginalBytesAndUnknownFence(t *testing.T) {
	for _, failing := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(failing), func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			before, err := os.ReadFile(filepath.Join(f.root, stateName))
			if err != nil {
				t.Fatal("control read failed")
			}
			p := closeprobe.New(t)
			cause := &closeprobe.Receipt{Owner: "publication file"}
			p.FileFaultAt, p.FileCause = failing, cause
			f.faults.CloseFD, f.faults.CloseFile = p.CloseFD, p.CloseFile
			err = f.store.RevokeApproval(context.Background(), 1)
			if !errors.Is(err, cause) || fault.OutcomeUnknown(err) != (failing == 4) || !f.store.poisoned {
				t.Fatal("publication file-close failure was silently accepted or misclassified")
			}
			closeprobe.SafeStoreError(t, err)
			after, readErr := os.ReadFile(filepath.Join(f.root, stateName))
			if readErr != nil || bytes.Equal(before, after) != (failing < 4) {
				t.Fatal("pre/post publication failure violated byte guarantees")
			}
			if closed := f.store.Close(); !errors.Is(closed, cause) || closed != f.store.Close() {
				t.Fatal("Close lost publication cleanup uncertainty")
			}
			assertConsumed(t, f.store.disk, p, 2)
			entries, err := os.ReadDir(f.root)
			if err != nil || len(entries) != 2 {
				t.Fatal("publication leaked disposable temporary state")
			}
		})
	}
}

func TestLateTemporaryCleanupFailureCannotMasqueradeAsKnownRefusal(t *testing.T) {
	f := fixtureState(t)
	next := f.store.current
	next.Revision++
	cause := errors.New("symbolic current-consent refusal")
	err := f.store.commitWithPublication(context.Background(), next, func(func() error) error {
		entries, err := os.ReadDir(f.root)
		if err != nil {
			t.Fatal("disposable temporary inventory unavailable")
		}
		found := 0
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".computer-access-") && strings.HasSuffix(entry.Name(), ".tmp") {
				found++
				// Replace only this call's disposable temporary entry with a test
				// directory. The adapter's ordinary unlink must now fail safely;
				// the temp fixture owns its eventual directory cleanup.
				path := filepath.Join(f.root, entry.Name())
				if err := os.Remove(path); err != nil {
					t.Fatal("temporary fixture removal failed")
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal("temporary fixture directory failed")
				}
			}
		}
		if found != 1 {
			t.Fatal("expected one exact call-owned temporary entry")
		}
		return cause
	})
	if !f.store.poisoned || !errors.Is(err, cause) || (!errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EISDIR)) || fault.OutcomeUnknown(err) {
		t.Fatal("late entry cleanup failure hid its cause or left a usable owner")
	}
	closeprobe.SafeStoreError(t, err)
}

// This injects a symbolic sync receipt error on disposable state. It does not
// reproduce a physical OS sync/close refusal or an installed incident.
func TestConstructorRetainsRestoreSyncCause(t *testing.T) {
	f := fixtureState(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("symbolic restore sync receipt")
	factory := func(root string) (*disk.Disk, error) {
		operations := disk.Native()
		operations.SyncSnapshot = func(int) error { return cause }
		return disk.Open(context.Background(), root, operations)
	}
	owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
	if owner != nil {
		owner.Close()
		t.Fatal("failed restore returned an owner")
	}
	if !fault.OutcomeUnknown(err) {
		t.Fatal("restore lost existing publication uncertainty")
	}
	if !errors.Is(err, cause) {
		t.Fatal("restore discarded the original sync cause")
	}
}

func TestARefusedOpeningKeepsItsTextAndCauses(t *testing.T) {
	root := closeprobe.PrivateRoot(t)
	for _, constructor := range []func(string, Binding, clock.Clock) (*Repo, error){Create, Open} {
		for _, invalid := range []struct {
			binding Binding
			clock   clock.Clock
		}{{Binding{}, newClock()}, {testBinding, nil}} {
			owner, err := constructor(root, invalid.binding, invalid.clock)
			if owner != nil {
				t.Fatal("validation refusal returned an owner")
			}
			closeprobe.SafeStoreError(t, err)
		}
	}
	missing := filepath.Join(root, "missing")
	owner, err := Open(missing, testBinding, newClock())
	var pathErr *os.PathError
	if owner != nil || !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pathErr) {
		t.Fatal("pre-acquisition refusal lost its native cause")
	}
	closeprobe.SafeStoreError(t, err)
	owner, err = Open(root, testBinding, newClock())
	if owner != nil || !errors.Is(err, unix.ENOENT) {
		t.Fatal("missing state was not refused")
	}
	closeprobe.SafeStoreError(t, err)
	// The missing state still cannot be restored by a second attempt.
	owner, err = Open(root, testBinding, newClock())
	if owner != nil || err == nil {
		t.Fatal("a refused opening fabricated a restorable state")
	}
}

func TestRestoreBarrierFailureDoesNotEnableUnknownPublishedAuthority(t *testing.T) {
	for _, kind := range []string{"file-sync", "directory-sync", "post-sync-race"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			f.faults.SyncDirectory = func(int) error { return unix.EIO }
			p, original := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
				Revision:    1,
				Admission:   f.admission,
				Participant: f.participant,
			})
			if p != nil || !fault.OutcomeUnknown(original) {
				t.Fatal("publication was not retained as unknown")
			}
			f.store.Close()
			file := filepath.Join(f.root, stateName)
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			fileSyncs, dirSyncs := 0, 0
			factory := func(root string) (*disk.Disk, error) {
				operations := disk.Native()
				operations.SyncSnapshot = func(fd int) error {
					fileSyncs++
					if kind == "file-sync" {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				operations.SyncDirectory = func(fd int) error {
					dirSyncs++
					if kind == "directory-sync" {
						return unix.EIO
					}
					if err := unix.Fsync(fd); err != nil {
						return err
					}
					if kind == "post-sync-race" {
						return os.WriteFile(file, []byte("{corrupt-after-sync"), 0600)
					}
					return nil
				}
				return disk.Open(context.Background(), root, operations)
			}
			owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
			if owner != nil {
				owner.Close()
				t.Fatal("failed restore barrier enabled authority")
			}
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			if !fault.OutcomeUnknown(original) || fileSyncs != 1 || (kind == "file-sync" && dirSyncs != 0) || (kind != "file-sync" && dirSyncs != 1) {
				t.Fatal("restore bypassed durability guard or changed original outcome")
			}
			after, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if kind != "post-sync-race" && string(after) != string(before) {
				t.Fatal("failed reconciliation replayed or rewrote the admission")
			}
			entries, err := os.ReadDir(f.root)
			if err != nil || len(entries) != 2 {
				t.Fatal("restore created a second journal or publication")
			}
		})
	}
}

func TestRestoreMustSyncExactObservedFileAndDirectoryBeforeUse(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	f.faults.SyncDirectory = func(int) error { return unix.EIO }
	_, original := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    1,
		Admission:   f.admission,
		Participant: f.participant,
	})
	if !fault.OutcomeUnknown(original) {
		t.Fatal("expected publication unknown")
	}
	f.store.Close()
	raw, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	calls := []string{}
	factory := func(root string) (*disk.Disk, error) {
		operations := disk.Native()
		operations.SyncSnapshot = func(fd int) error { calls = append(calls, "file"); return unix.Fsync(fd) }
		operations.SyncDirectory = func(fd int) error { calls = append(calls, "directory"); return unix.Fsync(fd) }
		return disk.Open(context.Background(), root, operations)
	}
	owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if strings.Join(calls, ",") != "file,directory" {
		t.Fatal("visible bytes promoted before native durability barrier")
	}
	if status(t, owner).Revision != 2 || snapshot(t, owner, "main").Participant == nil || !fault.OutcomeUnknown(original) {
		t.Fatal("restore replayed admission or rewrote its original unknown result")
	}
	after, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil || string(after) != string(raw) {
		t.Fatal("restore did not observe the exact original publication")
	}
}

// predecessorAcceptsState encodes how the retained predecessor image (0.5.24,
// main 9de07bcf) opens computer-access.json while it opens the Computer Store.
// It is this tree's document.DecodeState plus that commit's literal bounds (1 MiB file,
// 256 participants). The reader is in internal/disk (the bytes) and in
// internal/document, document.go (the fields), state.go (DecodeState) and
// verify.go with domain/authority (the checks), so it stands for that image only while those
// accept no document that 0.5.24 refused. A refusal fails the predecessor's
// whole Store constructor.
func predecessorAcceptsState(root string, b Binding) error {
	info, err := os.Lstat(filepath.Join(root, stateName))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() < 1 || info.Size() > 1024*1024 {
		return errors.New("state file refused")
	}
	raw, err := os.ReadFile(filepath.Join(root, stateName))
	if err != nil {
		return err
	}
	var d struct {
		Schema       int                        `json:"schema"`
		ProfileID    string                     `json:"profileId"`
		OwnerID      string                     `json:"ownerId"`
		ComputerID   string                     `json:"computerId"`
		Revision     string                     `json:"revision"`
		Generation   string                     `json:"generation"`
		SeenApproval bool                       `json:"seenApproval"`
		Approval     json.RawMessage            `json:"approval"`
		Participants map[string]json.RawMessage `json:"participants"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || d.Schema != 1 || d.Participants == nil || len(d.Participants) > 256 {
		return errors.New("schema or participant bound refused")
	}
	_, err = document.DecodeState(b, raw)
	return err
}

// laterReleaseSnapshot writes the canonical schema-1 snapshot a later release
// may produce once its write bound is lifted: the same encoding, more
// participants than this build writes. It replaces the closed Store's bytes.
func laterReleaseSnapshot(t *testing.T, f stateFixture, participants int) []byte {
	t.Helper()
	s := document.State{
		Revision:     9,
		Generation:   f.approval.Generation,
		SeenApproval: true,
		Approval:     &f.approval,
		Participants: map[string]document.RetainedParticipant{},
	}
	for i := range participants {
		admission := f.admission
		admission.AuthorityID = fmt.Sprintf("authority-%d", i)
		g, err := authority.Derive(f.approval, admission, f.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		p, err := authority.Create(*g, authority.ParticipantAdmission{
			ParticipantID:     fmt.Sprintf("participant-%d", i),
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
		})
		if err != nil {
			t.Fatal(err)
		}
		s.Participants[p.ParticipantID] = document.RetainedParticipant{
			Value:   *p,
			Revoked: i%2 == 0,
		}
	}
	raw, err := document.EncodeNextState(testBinding, s, s)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRestoreRejectsInflatedOrBrokenDelegation(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	_, err := seedChild(context.Background(), f.store, "main", authority.Delegation{
		ParticipantAdmission: authority.ParticipantAdmission{
			ParticipantID:     "child",
			Role:              authority.Critic,
			MutationOwnership: authority.NoOwnership,
		},
		Narrowing: &authority.Narrowing{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        f.workspace,
				Mode:        authority.Exact,
				Paths:       []string{f.workspace + "/README.md"},
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Read},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.store.Close()
	for _, kind := range []string{"scope", "capability", "expiry", "generation", "missing-parent", "cycle", "revoked-parent", "exclusion"} {
		t.Run(kind, func(t *testing.T) {
			n := f.store.current
			n.Participants = map[string]document.RetainedParticipant{}
			for id, v := range f.store.current.Participants {
				n.Participants[id] = document.RetainedParticipant{
					Value:   document.CopyParticipant(v.Value),
					Revoked: v.Revoked,
				}
			}
			child := n.Participants["child"]
			switch kind {
			case "scope":
				child.Value.Grant.Workspaces[0].Root = f.home
				child.Value.Grant.Workspaces[0].Paths = []string{f.home + "/README.md"}
			case "capability":
				child.Value.Grant.Capabilities = append(child.Value.Grant.Capabilities, authority.Shell)
			case "expiry":
				child.Value.Grant.ExpiresAt = child.Value.Grant.ExpiresAt.Add(time.Hour)
			case "generation":
				child.Value.Grant.ComputerGeneration++
			case "missing-parent":
				child.Value.ParentParticipantID = "absent"
			case "cycle":
				parent := n.Participants["main"]
				parent.Value.ParentParticipantID = "child"
				n.Participants["main"] = parent
			case "revoked-parent":
				parent := n.Participants["main"]
				parent.Revoked = true
				n.Participants["main"] = parent
			case "exclusion":
				parent := n.Participants["main"]
				parent.Value.Grant.ExcludedPaths = []authority.Exclusion{{
					WorkspaceID:       "work",
					Path:              f.workspace + "/README.md",
					RestrictionSource: authority.TaskGrantSource,
				}}
				n.Participants["main"] = parent
			}
			n.Participants["child"] = child
			raw, err := document.EncodeState(testBinding, n)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
				t.Fatal(err)
			}
			s, err := Open(f.root, testBinding, f.clock)
			if s != nil {
				s.Close()
				t.Fatal("restore widened delegated authority")
			}
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
		})
	}
}

// Opening a store sweeps what its own writes left.
func TestOpeningSweepsWhatItsOwnWritesLeft(t *testing.T) {
	f := fixtureState(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(f.root, ".computer-access-"+strings.Repeat("a", 32)+".tmp")
	if err := os.WriteFile(left, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Lstat(left); !os.IsNotExist(err) {
		t.Fatal("left", err)
	}
}

// Creating a store refuses over what only a served profile leaves, through the
// constructor that production calls.
func TestCreateRefusesOverAServedProfile(t *testing.T) {
	for name, content := range map[string]string{
		lockName:                                    journalMarker,
		transitionName:                              "{}",
		stopLedgerName:                              "{}",
		stopWitnessName:                             "{}",
		"computer-connection-check.json":            "{}",
		"computer-connection-check.present":         "{}",
		"computer-connection-check-history.json":    "{}",
		"computer-connection-check-history.present": "{}",
	} {
		t.Run(name, func(t *testing.T) {
			root := closeprobe.PrivateRoot(t)
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if s, err := Create(root, testBinding, newClock()); err == nil {
				s.Close()
				t.Fatal("created over it")
			}
			if _, err := os.Lstat(filepath.Join(root, stateName)); !os.IsNotExist(err) {
				t.Fatal("a store was made", err)
			}
		})
	}
}
