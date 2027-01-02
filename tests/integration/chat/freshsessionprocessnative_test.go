//go:build darwin || linux

package chat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/boot"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/tests/support/role"
)

// Actual native stores and filesystem. The old owner is closed without a clean
// handoff, with a real prepared/unknown journal record but no workspace effect.
// This does not establish process death, arbitrary descendant closure, Electron
// selection or permission to replay any old operation.
func abandonedProfile(t *testing.T) role.Launch {
	t.Helper()
	launch := mutableProfile(t, "owner", "Farol Dev")
	old := role.Start(t, launch, role.Generation)
	workspace, _ := workspaceBelow(t, launch.Profile.Root, "retained native recovery text\n")
	if err := os.WriteFile(filepath.Join(workspace, "untouched.txt"), []byte("unrequested recovery canary\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	// Seed the closed profile through its native repositories before the CLI reopens it.
	ctx := context.Background()
	computer := filepath.Join(launch.Profile.Root, "computer")
	const workspaceID = "00000000-0000-4000-8000-000000000004"
	var stat unix.Stat_t
	if err := unix.Lstat(workspace, &stat); err != nil {
		t.Fatal(err)
	}
	approval := authority.Approval{
		OwnerID:    launch.OwnerID,
		ComputerID: launch.ComputerID,
		Generation: 1,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: workspaceID,
			Root:        workspace,
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: fmt.Sprint(stat.Dev),
				Inode:  fmt.Sprint(stat.Ino),
			},
		}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    time.Now().Add(time.Hour).Truncate(time.Millisecond).UTC(),
	}
	grant, err := accessrepo.OpenMode(context.Background(), "open", computer, accessrepo.Binding{
		ProfileID:  launch.Profile.ProfileID,
		OwnerID:    launch.OwnerID,
		ComputerID: launch.ComputerID,
	}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	status, err := grant.Status(ctx)
	if err == nil {
		err = grant.UpdateApproval(ctx, repoport.ApprovalParams{
			Revision: status.Revision,
			Approval: approval,
		})
	}
	if err = errors.Join(err, grant.Close()); err != nil {
		t.Fatal(err)
	}
	journal, err := mutationrepo.New(ctx, seamMutationRoot(t, computer))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := journal.Close(); err != nil {
			t.Error(err)
		}
	}()
	binding := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: "unknown-write",
			OwnerID:     launch.OwnerID,
			ProfileID:   launch.Profile.ProfileID,
			ComputerID:  launch.ComputerID,
		},
		ComputerGeneration: 1,
		WorkspaceID:        workspaceID,
		RelativePath:       "note.md",
		RequestDigest:      strings.Repeat("a", 64),
	}
	prepared, err := mutation.NewPrepared(binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = journal.AdmitMutation(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	uncertain, err := prepared.Refuse(mutation.Failure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = journal.SaveMutation(ctx, uncertain); err != nil {
		t.Fatal(err)
	}
	launch.StoreMode = "open"
	launch.SettingsMutations = false
	launch.HostLifetimeID, launch.ChildLaunchID = "recovery-host", "recovery-child"
	return launch
}

const freshProcessBuild = "fresh-native-process-fixture"

func TestFreshSessionCLIChild(t *testing.T) {
	if os.Getenv("FAROL_TEST_FRESH_CLI_CHILD") != "1" {
		t.Skip("Only the disposable fresh-session parent launches this helper")
	}
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		os.Exit(2)
	}
	boot.BuildID = freshProcessBuild
	os.Exit(runEngine(os.Args[separator+1:], os.Stdin, os.Stdout, os.Stderr))
}

// Real child processes and production CLI/framing on disposable stores. No
// Electron, provider, Send, Shell, installed profile or previous recovery runs.
func TestFreshSessionCLIReopenWithCurrentDrainAndNormalTerminal(t *testing.T) {
	launch := abandonedProfile(t)
	// The profile's marker, which serve reads in its state directory.
	marker := fmt.Sprintf(`{"schema":"farol-native-profile/2","profileId":%q,"computerId":%q}`+"\n", launch.Profile.ProfileID, launch.ComputerID)
	if err := os.WriteFile(filepath.Join(launch.Profile.Root, "profile.json"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	// A host lifetime composes the settings delivery, which the drain judges over
	// the saved document, as every desktop has one by then.
	saved, err := document.Default(launch.ComputerID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(launch.Profile.Root), "config.json"), document.File(saved), 0600); err != nil {
		t.Fatal(err)
	}
	before := recoverySnapshot(t, launch.Profile.Root)
	var previousGeneration string
	for n := 0; n < 2; n++ {
		generation := freshProcessJourney(t, launch, n)
		if generation == "" || generation == previousGeneration {
			t.Fatal("separate processes did not receive new backend generations")
		}
		previousGeneration = generation
		after := recoverySnapshot(t, launch.Profile.Root)
		for key, value := range before {
			if after[key] != value {
				t.Fatal("child startup/drain changed original history or UNKNOWN", key)
			}
		}
	}
}

func freshProcessJourney(t *testing.T, launch role.Launch, n int) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable,
		"-test.run=^TestFreshSessionCLIChild$", "--", "serve",
		"--state-directory", filepath.Dir(launch.Profile.Root),
		"--owner", launch.OwnerID, "--computer", launch.ComputerID,
		"--home", launch.Home, "--startup-mode", "fresh",
		"--host-lifetime", fmt.Sprintf("fresh-process-host-%d", n),
		"--child-launch", fmt.Sprintf("fresh-process-child-%d", n))
	// No inherited account, provider or runtime environment is needed.
	cmd.Env = []string{"FAROL_TEST_FRESH_CLI_CHILD=1"}
	cmd.WaitDelay = 2 * time.Second
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = in.Close()
			cancel() // exact test-owned child only; a timeout never counts as PASS
			_ = cmd.Wait()
			t.Logf("unconfirmed child terminal; diagnostics: %s", diagnostics.String())
		}
	}()
	var peer *wire.Context
	requestID := 0
	invoke := func(method string, body any, operation string) *wire.Outcome {
		t.Helper()
		requestID++
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := wire.Request{
			Jsonrpc: "2.0",
			Id:      fmt.Sprintf("desktop-call:c0000000-0000-4000-8000-000000000001:%d", requestID),
			Method:  method,
			Params: wire.Call{
				Context: peer,
				Body:    raw,
			},
		}
		if operation != "" {
			request.Params.OperationId = &operation
		}
		raw, err = json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if err = ipc.WriteFrame(in, raw); err != nil {
			t.Fatal("fresh CLI request failed; no retry", err)
		}
		raw, err = ipc.ReadFrame(out)
		if err != nil {
			t.Fatal("fresh CLI outcome unconfirmed; no retry", err)
		}
		var response wire.Response
		if err = json.Unmarshal(raw, &response); err != nil || response.Error != nil || response.Result == nil || response.Id == nil || *response.Id != request.Id {
			t.Fatalf("fresh CLI protocol failure: %s (%v)", raw, err)
		}
		return response.Result
	}
	hello := invoke("core.handshake", wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       freshProcessBuild,
		ProfileId:     launch.Profile.ProfileID,
	}, "")
	var identity wire.Identity
	if hello.Status != "ok" || json.Unmarshal(hello.Data, &identity) != nil || identity.BackendGeneration != hello.Context.BackendGeneration {
		t.Fatal("fresh CLI identity unavailable", hello)
	}
	peer = &hello.Context
	if !slices.Contains(identity.Capabilities, "core.fresh.close") {
		t.Fatal("fresh drain not exposed")
	}
	for _, forbidden := range []string{"core.retirement.prepare", "core.retirement.ack", "computer.settings.write", "computer.settings.edit"} {
		if slices.Contains(identity.Capabilities, forbidden) {
			t.Fatal("unqualified previous-session/mutation capability", forbidden)
		}
	}
	invalid := invoke("core.fresh.close", map[string]bool{"unexpected": true}, "invalid-close")
	if invalid.Status != "refused" {
		t.Fatal("open close request admitted", invalid)
	}
	closed := invoke("core.fresh.close", wire.CoreFreshClose{}, "current-close")
	var drained wire.CoreFreshClosed
	if closed.Status != "ok" || json.Unmarshal(closed.Data, &drained) != nil || !drained.Drained {
		t.Fatal("current child drain unconfirmed", closed)
	}
	duplicate := invoke("core.fresh.close", wire.CoreFreshClose{}, "second-close")
	if duplicate.Status != "refused" {
		t.Fatal("fresh drain admitted twice", duplicate)
	}
	if err = in.Close(); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	waited = true
	if err != nil || ctx.Err() != nil || cmd.ProcessState == nil || !cmd.ProcessState.Exited() || cmd.ProcessState.ExitCode() != 0 || diagnostics.Len() != 0 {
		t.Fatalf("normal terminal unconfirmed: %v, context %v, diagnostics %s", err, ctx.Err(), diagnostics.String())
	}
	t.Logf("child %d generation %s: current drained=true, exit=0, unforced", n, identity.BackendGeneration)
	return identity.BackendGeneration
}
