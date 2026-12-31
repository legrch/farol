//go:build darwin || linux

package startup_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/role"
	"golang.org/x/sys/unix"
)

// answered is the data of one method that must answer ok under operation.
func answered[Out any](s *session, operation, method string, body any) (out Out) {
	s.t.Helper()
	outcome := s.send(context.Background(), operation, method, body)
	if outcome.Status != "ok" {
		s.t.Fatal(method, outcome.Status, outcome.Code)
	}
	if err := json.Unmarshal(outcome.Data, &out); err != nil {
		s.t.Fatal(method, err)
	}
	return out
}

// built composes the core of launch under a build that a folder check can be
// recorded for. It is closed by the caller.
func built(t *testing.T, launch nativeLaunch, generation string) (*session, func() error) {
	t.Helper()
	client, desktop := container.Tunnel()
	runtime, err := container.NewNativeRuntime(context.Background(), launch, generation, strings.Repeat("a", 64), client, desktop)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	methods, err := runtime.Methods()
	if err != nil {
		t.Fatal(err)
	}
	return &session{t: t, launch: launch, methods: methods}, runtime.Close
}

// publish gives a run the saved settings and the desktop's facts.
func publish(s *session) wire.SettingsDocumentAnswer {
	s.t.Helper()
	published := answered[wire.SettingsDocumentAnswer](s, "publish", "computer.settings.document.publish", wire.Empty{})
	if published.Status != "done" {
		s.t.Fatalf("published: %+v", published)
	}
	// The authority is refused until the desktop said what only it knows.
	s.push("1", false)
	return published
}

// approveToWrite grants folder for reading and writing, as the owner does in the
// window.
func approveToWrite(s *session, folder string) (workspace string) {
	s.t.Helper()
	publish(s)
	identity, err := folderrepo.Roots{}.Identity(folder)
	if err != nil {
		s.t.Fatal(err)
	}
	label := "Work"
	change := func(operation string, body wire.ComputerAuthorityChange) wire.ComputerAuthorityChanged {
		made := answered[wire.ComputerAuthorityChanged](s, operation, "computer.authority.change", body)
		if made.Status != "done" {
			s.t.Fatal(operation, made.Status, code(made.Code))
		}
		return made
	}
	added := change("add", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.add-workspace"}`, Add: &wire.ComputerAuthorityAdd{Picked: &wire.FolderPicked{Answer: "chosen", Root: &folder, Label: &label,
			Identity: &wire.FolderRootIdentity{Device: identity.Device, Inode: identity.Inode}}}})
	id := code(added.WorkspaceId)
	change("write", wire.ComputerAuthorityChange{Command: `{"kind":"computer.update-access","workspaceId":"` + id + `","access":"write"}`,
		Change: &wire.SettingsDocumentChange{Kind: "access", Now: "2026-12-23T00:00:00.000Z", Input: `{"workspaceId":"` + id + `","access":"write"}`}})
	change("verify", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + id + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: id}})
	return id
}

// editOnce previews one edit of file, confirms it and acknowledges its durable
// outcome.
func editOnce(s *session, workspace, file string) {
	s.t.Helper()
	soon := func() string { return fmt.Sprint(time.Now().Add(10 * time.Second).UnixMilli()) }
	asked := answered[wire.FolderPreviewAnswer](s, "prepare", "computer.folder.prepare", wire.FolderPrepareRequest{WorkspaceId: workspace})
	if asked.Status != "done" {
		s.t.Fatal("no file may be chosen", asked.Status, code(asked.Code))
	}
	previewed := answered[wire.FolderPreviewAnswer](s, "preview", "computer.folder.preview",
		wire.FolderPreviewRequest{WorkspaceId: workspace, Answer: "chosen", Path: &file})
	if previewed.Preview == nil {
		s.t.Fatal("no preview", previewed.Status, code(previewed.Code))
	}
	operation := previewed.Preview.OperationId
	made := answered[wire.FolderMutationAnswer](s, operation, "computer.folder.apply",
		wire.FolderApplyRequest{OperationId: operation, OldText: "before", NewText: "after", DeadlineMillis: soon()})
	if made.Status != "done" || made.Mutation == nil || made.Mutation.ResultRetention != "durable" {
		s.t.Fatalf("no durable receipt of the edit: %s %s %+v", made.Status, code(made.Code), made.Mutation)
	}
	known := answered[wire.FolderAnswer](s, "ack", "computer.folder.acknowledge",
		wire.FolderResultRequest{OperationId: operation, DeadlineMillis: soon()})
	if known.Status != "done" {
		s.t.Fatal("the delivery ACK is unconfirmed", known.Status, code(known.Code))
	}
}

// A fresh session with settings mutations over the history of a run that ended
// without a retirement: it says whether a command of that run has no proven end,
// makes a new edit exactly once, drains, and leaves every file of the runs
// before as it was. It is opened so twice.
func TestNativeFreshSessionWritableReopenRetainsTheOriginalUnknown(t *testing.T) {
	for name, interrupted := range map[string]bool{"unknown edit": false, "command reservation without an end": true} {
		t.Run(name, func(t *testing.T) {
			launch := role.Stateful(t, abandonedRun(t))
			if interrupted {
				reserveCommand(t, launch)
			}
			folder := filepath.Join(launch.Profile.Root, "workspace")
			before := retained(t, launch)
			launch.StartupMode, launch.SettingsMutations = "fresh", true
			var workspace string
			for n := range 2 {
				runtime, end := built(t, launch, fmt.Sprintf("fresh-writable-%d", n))
				if _, offered := runtime.methods["core.retirement.prepare"]; offered {
					t.Fatal("old retirement route exposed")
				}
				observed := answered[wire.CoreFreshStatus](runtime, "", "core.fresh.status", wire.Empty{})
				if observed.InterruptedCommand != interrupted {
					t.Fatal("the history was not told as it is", observed.InterruptedCommand)
				}
				if n == 0 {
					workspace = approveToWrite(runtime, folder)
				} else {
					publish(runtime)
				}
				file := filepath.Join(folder, fmt.Sprintf("new-canary-%d.txt", n))
				if err := os.WriteFile(file, []byte("before"), 0o600); err != nil {
					t.Fatal(err)
				}
				editOnce(runtime, workspace, file)
				if data, err := os.ReadFile(file); err != nil || string(data) != "after" {
					t.Fatal("new file edit did not execute", string(data), err)
				}
				answered[wire.CoreFreshClosed](runtime, "close-current", "core.fresh.close", wire.CoreFreshClose{})
				if err := end(); err != nil {
					t.Fatal(err)
				}
				after := retained(t, launch)
				for key, original := range before {
					// The new canary changes this directory's version. Every file
					// and journal that was there stays exact.
					if key == "/workspace" {
						continue
					}
					if after[key] != original {
						t.Fatal("fresh write/reopen changed original UNKNOWN or history", key)
					}
				}
			}
		})
	}
}

// reserveCommand leaves the reservation of a writing command without an end, in
// the actual journal, with no process and no receipt of an exit or cleanup.
func reserveCommand(t *testing.T, launch role.Launch) {
	t.Helper()
	computer := filepath.Join(launch.Profile.Root, "computer")
	var root unix.Stat_t
	if err := unix.Lstat(computer, &root); err != nil {
		t.Fatal(err)
	}
	journal, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: computer, Device: uint64(root.Dev), Inode: root.Ino, OwnerUID: root.Uid})
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	scope := processdomain.ConnectorScope{Host: connector.Host{ProfileID: launch.Profile.ProfileID, BackendGeneration: "old-backend", BuildID: "old-build", RuntimeID: "old-runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 1}, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, CallID: "old-call", ComputerGeneration: 1, Generation: 1}
	reservation, err := journal.ConnectorProcessReservation(scope)
	if err != nil {
		t.Fatal(err)
	}
	intent := processdomain.Intent{OperationID: "interrupted-shell-write", Binding: authority.Binding{Identity: authority.Identity{OwnerID: launch.OwnerID, SessionID: "old-session", TaskID: "old-task", TaskEpoch: 1}, ParticipantID: "old-participant", TurnID: "old-turn"}, Seal: processdomain.Seal{Write: true, Digest: strings.Repeat("a", 64), WorkspaceID: "old-workspace", Root: workspace, Cwd: workspace, RootIdentity: authority.RootIdentity{Device: "12", Inode: "34"}}, Deadline: time.Unix(1900000000, 0)}
	receipt, err := reservation.Reserve(context.Background(), intent)
	if err != nil || receipt == nil {
		t.Fatal("old write reservation missing", err)
	}
}
