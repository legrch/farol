//go:build darwin || linux

package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/role"
)

// Actual native stores, Chat owner/gate/known journal receipt, Computer policy,
// per-operation lease, canonical transport and filesystem run together. Roots
// and consent are disposable test inputs: no Electron startup, installed state,
// real owner consent, provider/browser or crash/reopen acceptance is claimed.
func TestComputerNativeSelectedChatJournalToWorkspace(t *testing.T) {
	role.Native(t)
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	private := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	state, records, workRoot, home := private("computer-state"), private("chat-journal"), private("workspace"), private("home")
	const contents = "Disposable Computer read through the actual Chat owner.\n"
	if err := os.WriteFile(filepath.Join(workRoot, "note.md"), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workRoot, "AGENTS.md"), []byte("Disposable instructions; no authority.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var js, ws unix.Stat_t
	if err := unix.Lstat(records, &js); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lstat(workRoot, &ws); err != nil {
		t.Fatal(err)
	}
	profile, backend := "disposable-profile", "actual-fixture-backend"
	journalRepo, err := lifecyclerepo.New(ctx, lifecyclerepo.Root{
		Path:      records,
		ProfileID: profile,
		Device:    uint64(js.Dev),
		Inode:     uint64(js.Ino),
		OwnerUID:  uint32(os.Geteuid()),
	}, lifecyclerepo.Limits{
		Bytes:   1024 * 1024,
		Records: 256,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := journalRepo.Close(); err != nil {
			t.Error(err)
		}
	})
	owner, err := lifecyclecap.New(ctx, journal.Scope{
		ProfileID:         profile,
		BackendGeneration: backend,
	}, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          journalRepo,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	binding := turn.TurnBinding{
		ProfileID:         profile,
		BackendGeneration: backend,
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         7,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "admit-turn",
		TurnGeneration:    11,
	}
	intent := sha256.Sum256([]byte("bounded-native-fixture"))
	handle, err := owner.Admit(ctx, capabilityport.AdmitParams{
		Binding: binding,
		Digest:  hex.EncodeToString(intent[:]),
	})
	if err != nil || handle == nil {
		t.Fatalf("known Chat admission: %v", err)
	}
	admitted, err := admissioncap.New(handle)
	if err != nil {
		t.Fatal(err)
	}
	store, err := accessrepo.Create(state, accessrepo.Binding{
		ProfileID:  profile,
		OwnerID:    binding.OwnerID,
		ComputerID: "computer",
	}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	approval := authority.Approval{
		OwnerID:    binding.OwnerID,
		ComputerID: "computer",
		Generation: 3,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        workRoot,
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: fmt.Sprint(ws.Dev),
				Inode:  fmt.Sprint(ws.Ino),
			},
		}},
		Capabilities: []authority.Capability{authority.Read, authority.List},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    time.Now().Truncate(time.Millisecond).Add(time.Hour),
	}
	if err := store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: 0,
		Approval: approval,
	}); err != nil {
		t.Fatal(err)
	}
	participant, err := store.Admit(ctx, repoport.AdmitParticipantParams{
		Revision: 1,
		Admission: authority.Admission{
			Identity: authority.Identity{
				OwnerID:   binding.OwnerID,
				SessionID: binding.SessionID,
				TaskID:    binding.TaskID,
				TaskEpoch: binding.TaskEpoch,
			},
			AuthorityID:        "authority",
			ComputerID:         approval.ComputerID,
			ComputerGeneration: approval.Generation,
			Policy: authority.Policy{
				Workspaces: []authority.Scope{{
					WorkspaceID: "work",
					Root:        workRoot,
					Mode:        authority.Subtree,
					Access:      authority.ReadAccess,
				}},
				Capabilities: []authority.Capability{authority.Read, authority.List},
				Network:      authority.NoNetwork,
				Commands:     authority.NoCommands,
				ExpiresAt:    approval.ExpiresAt,
			},
		},
		Participant: authority.ParticipantAdmission{
			ParticipantID:     binding.ParticipantID,
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	route, err := ComputerForChat(store, admissionpeer.New(admitted), connector.ExecutionCeiling{
		Participant: *participant,
		Approval:    approval,
	}, filesystemclient.New(home))
	if err != nil {
		t.Fatal(err)
	}
	methods := workspaceCalls(route).Methods(wire.Context{
		ProfileId:         profile,
		BackendGeneration: backend,
	}, typedCalls(), true)
	read := wire.ComputerReadRequest{
		OwnerId:       binding.OwnerID,
		SessionId:     binding.SessionID,
		TaskId:        binding.TaskID,
		TaskEpoch:     "7",
		ParticipantId: binding.ParticipantID,
		TurnId:        binding.TurnID,
		Generation:    "11",
		CallId:        "read-note",
		WorkspaceId:   "work",
		RelativePath:  "note.md",
	}
	invoke := func(method string, body any) *envelope.Outcome {
		t.Helper()
		out := computerInvoke(t, methods[method], body)
		if out.Status != "ok" {
			t.Fatalf("%s: %+v", method, out)
		}
		return out
	}
	out := invoke("computer.workspace.read", read)
	// Authorization is a separate policy-only operation: a missing file is not
	// opened and legacy protected names remain withheld.
	probe := &computerv1.ReadRequest{
		OwnerId:       binding.OwnerID,
		SessionId:     binding.SessionID,
		TaskId:        binding.TaskID,
		TaskEpoch:     7,
		ParticipantId: binding.ParticipantID,
		TurnId:        binding.TurnID,
		Generation:    11,
		CallId:        "read-note",
		WorkspaceId:   "work",
		RelativePath:  "missing-diagnostic-fixture.md",
	}
	if granted := workspaceCalls(route).Authorize(ctx, probe); len(granted) != 64 {
		t.Fatalf("diagnostic authorization refused: %q", granted)
	}
	probe.RelativePath = ".env"
	if denied := workspaceCalls(route).Authorize(ctx, probe); denied != "" {
		t.Fatalf("protected diagnostic was authorized: %q", denied)
	}
	var decoded map[string]any
	if json.Unmarshal(out.Data, &decoded) != nil || decoded["text"] != contents {
		t.Fatalf("native read payload: %s", out.Data)
	}
	invoke("computer.workspace.catalogue", wire.ComputerCatalogueRequest{
		OwnerId:       read.OwnerId,
		SessionId:     read.SessionId,
		TaskId:        read.TaskId,
		TaskEpoch:     read.TaskEpoch,
		ParticipantId: read.ParticipantId,
		TurnId:        read.TurnId,
		Generation:    read.Generation,
		CallId:        "catalogue",
	})
	invoke("computer.workspace.bootstrap", wire.ComputerBootstrapRequest{
		OwnerId:           read.OwnerId,
		SessionId:         read.SessionId,
		TaskId:            read.TaskId,
		TaskEpoch:         read.TaskEpoch,
		ParticipantId:     read.ParticipantId,
		TurnId:            read.TurnId,
		Generation:        read.Generation,
		CallId:            "bootstrap",
		WorkspaceId:       "work",
		RelativeDirectory: ".",
	})
	// Discovery does not inventory child names. Real child creation/removal must
	// not invalidate a checked physical root; actual List keeps its snapshot guard.
	churnContext, stopChurn := context.WithCancel(ctx)
	churnDone := make(chan error, 1)
	churnStarted := make(chan struct{})
	go func() {
		child := filepath.Join(workRoot, "disposable-churn.tmp")
		first := true
		for churnContext.Err() == nil {
			if err := os.WriteFile(child, []byte("fixture"), 0600); err != nil {
				churnDone <- err
				return
			}
			if err := os.Remove(child); err != nil {
				churnDone <- err
				return
			}
			if first {
				close(churnStarted)
				first = false
			}
		}
		churnDone <- nil
	}()
	var churnErr error
	stopAndWait := sync.OnceFunc(func() { stopChurn(); churnErr = <-churnDone })
	t.Cleanup(stopAndWait)
	<-churnStarted
	for index := 0; index < 20; index++ {
		invoke("computer.workspace.catalogue", wire.ComputerCatalogueRequest{
			OwnerId:       read.OwnerId,
			SessionId:     read.SessionId,
			TaskId:        read.TaskId,
			TaskEpoch:     read.TaskEpoch,
			ParticipantId: read.ParticipantId,
			TurnId:        read.TurnId,
			Generation:    read.Generation,
			CallId:        fmt.Sprintf("catalogue-churn-%d", index),
		})
		invoke("computer.workspace.bootstrap", wire.ComputerBootstrapRequest{
			OwnerId:           read.OwnerId,
			SessionId:         read.SessionId,
			TaskId:            read.TaskId,
			TaskEpoch:         read.TaskEpoch,
			ParticipantId:     read.ParticipantId,
			TurnId:            read.TurnId,
			Generation:        read.Generation,
			CallId:            fmt.Sprintf("bootstrap-churn-%d", index),
			WorkspaceId:       "work",
			RelativeDirectory: ".",
		})
	}
	stopAndWait()
	if churnErr != nil {
		t.Fatal(churnErr)
	}

	if err := store.RevokeParticipant(ctx, binding.ParticipantID); err != nil {
		t.Fatal(err)
	}
	out = computerInvoke(t, methods["computer.workspace.read"], read)
	if out.Status != "refused" || out.Code != "COMPUTER_PARTICIPANT_NOT_FOUND" {
		t.Fatalf("revoked native owner disclosed: %+v", out)
	}
}
