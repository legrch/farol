package access

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

func TestNativeDiscoveryAcrossOuterExpiryFreshTurnReconnectAndColdRestore(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	writeInstruction(t, f, "AGENTS.md", "native rules")
	issuer := issuerLeases(t, f.store, f, ceiling, tasks)
	first := admittedLease(t, issuer, authority.List)
	f.clock.ms.Add(2000)
	for _, l := range []capabilityport.Execution{first, admittedLease(t, issuer, authority.List)} {
		contract := leasedWorkspace(t, f, l, filesystemclient.New(f.home))
		if out, err := contract.BootstrapWorkspace(context.Background(), bootstrapRequest(".")); err != nil || out == nil || !out.Complete {
			t.Fatalf("outer expiry bootstrap: %v", err)
		}
		if out, err := contract.ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{}); err != nil || out == nil {
			t.Fatalf("outer expiry catalogue: %v", err)
		}
	}
	tasks.change(func(b *authority.Binding) { b.TurnID = "trusted-turn-2" })
	n := &discoveryNative{Workspace: filesystemclient.New(f.home)}
	out, err := leasedWorkspace(t, f, first, n).BootstrapWorkspace(context.Background(), bootstrapRequest("."))
	if out != nil || len(n.inspections) != 0 {
		t.Fatal("old turn entered native")
	}
	expectContextFailure(t, err, "AUTHORITY_TASK_MISMATCH")
	// Reconnect and cold restore create new issuers from the SAME seal and
	// current trusted Task projection. They do not renew the old execution.
	issuer = issuerLeases(t, f.store, f, ceiling, tasks)
	second := admittedLease(t, issuer, authority.List)
	if out, err := leasedWorkspace(t, f, second, n).BootstrapWorkspace(context.Background(), bootstrapRequest(".")); err != nil || out == nil {
		t.Fatalf("fresh trusted turn: %v", err)
	}
	store := restored(t, f)
	old, err := leasedWorkspace(t, f, second, n).ListWorkspaces(context.Background(), workspacesvc.ListWorkspacesQuery{})
	if old != nil {
		t.Fatal("closed owner served cached collection")
	}
	expectContextFailure(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	third := admittedLease(t, issuerLeases(t, store, f, ceiling, tasks), authority.List)
	if out, err := leasedWorkspace(t, f, third, n).BootstrapWorkspace(context.Background(), bootstrapRequest(".")); err != nil || out == nil {
		t.Fatalf("cold restored bootstrap: %v", err)
	}
}

func TestNativeColdRestartNeedsCurrentTaskProofAndDoesNotReviveOldLease(t *testing.T) {
	f, ceiling, tasks := fixtureLeases(t)
	first := admittedLease(t, issuerLeases(t, f.store, f, ceiling, tasks), authority.Read)
	s := restored(t, f)
	f.clock.ms.Add(2000)
	failCode(t, first.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
		ParticipantID: "main",
		Inspect:       func(authority.Snapshot) error { return nil },
	}), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	issuer := issuerLeases(t, s, f, ceiling, tasks)
	nativeLeaseRead(t, f, admittedLease(t, issuer, authority.Read))
	tasks.binding = nil
	out, err := issuer.Admit(context.Background(), authority.Read)
	if out != nil {
		t.Fatal("restart manufactured admission proof")
	}
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
}

func TestEveryMutationSerializesWithDisclosureSnapshot(t *testing.T) {
	for _, kind := range []string{"approval", "approval-revoke", "participant", "participant-revoke"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			admit(t, f)
			started, done := make(chan struct{}), make(chan error, 1)
			err := f.store.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
				ParticipantID: "main",
				Inspect: func(v authority.Snapshot) error {
					go func() {
						close(started)
						var err error
						switch kind {
						case "approval":
							a := document.CopyApproval(f.approval)
							a.ExpiresAt = a.ExpiresAt.Add(time.Hour)
							err = f.store.UpdateApproval(context.Background(), repoport.ApprovalParams{
								Revision: 2,
								Approval: a,
							})
						case "approval-revoke":
							err = f.store.RevokeApproval(context.Background(), 2)
						case "participant":
							id := f.participant
							id.ParticipantID = "next"
							_, err = f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
								Revision:    2,
								Admission:   f.admission,
								Participant: id,
							})
						case "participant-revoke":
							err = f.store.RevokeParticipant(context.Background(), "main")
						}
						done <- err
					}()
					<-started
					select {
					case err := <-done:
						t.Fatalf("mutation crossed disclosure callback: %v", err)
					case <-time.After(10 * time.Millisecond):
					}
					v.Participant.Grant.Capabilities[0] = authority.Shell
					v.Approval.Workspaces[0].Root = f.home
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("mutation never completed")
			}
			if status(t, f.store).Revision != 3 {
				t.Fatal("mutation did not publish one revision")
			}
			v := snapshot(t, f.store, "next")
			if kind == "participant" && (v.Participant == nil || v.Participant.Grant.Capabilities[0] != authority.Read || v.Approval.Workspaces[0].Root != f.workspace) {
				t.Fatal("callback changed owner state")
			}
		})
	}
}

func TestPrivateNativeStateRefusesUnsafeFilesAndExternalChanges(t *testing.T) {
	cases := []string{"mode", "symlink", "hardlink", "fifo", "directory", "missing", "corrupt", "truncated", "oversized", "valid-replacement", "root-replaced", "lock-replaced"}
	for _, kind := range cases {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			admit(t, f)
			file := filepath.Join(f.root, stateName)
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "mode":
				err = os.Chmod(file, 0644)
			case "symlink":
				err = os.Rename(file, filepath.Join(f.home, "original"))
				if err == nil {
					err = os.Symlink(filepath.Join(f.home, "original"), file)
				}
			case "hardlink":
				err = os.Link(file, filepath.Join(f.home, "alias"))
			case "fifo":
				err = os.Remove(file)
				if err == nil {
					err = unix.Mkfifo(file, 0600)
				}
			case "directory":
				err = os.Remove(file)
				if err == nil {
					err = os.Mkdir(file, 0700)
				}
			case "missing":
				err = os.Remove(file)
			case "corrupt":
				err = os.WriteFile(file, []byte("{broken"), 0600)
			case "truncated":
				err = os.WriteFile(file, raw[:len(raw)/2], 0600)
			case "oversized":
				err = os.WriteFile(file, make([]byte, 1024*1024+1), 0600)
			case "valid-replacement":
				n := f.store.current
				n.Revision++
				var changed []byte
				changed, err = document.EncodeState(testBinding, n)
				if err == nil {
					err = os.WriteFile(filepath.Join(f.root, "replacement"), changed, 0600)
				}
				if err == nil {
					err = os.Rename(filepath.Join(f.root, "replacement"), file)
				}
			case "root-replaced":
				err = os.Rename(f.root, f.root+"-old")
				if err == nil {
					err = os.Mkdir(f.root, 0700)
				}
			case "lock-replaced":
				err = os.Remove(filepath.Join(f.root, lockName))
				if err == nil {
					err = os.WriteFile(filepath.Join(f.root, lockName), nil, 0600)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			called := 0
			err = f.store.WithSnapshot(context.Background(), repoport.WithSnapshotParams{
				ParticipantID: "main",
				Inspect:       func(authority.Snapshot) error { called++; return nil },
			})
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			if called != 0 || fault.OutcomeUnknown(err) {
				t.Fatal("unsafe source became missing authority or disclosed state")
			}
		})
	}
}
