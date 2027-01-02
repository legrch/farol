//go:build darwin || linux

// Package handoff_test drives a coding task handoff against a stand-in for the
// Codex App Server. The proxy is a real child process under the native boundary;
// the server, its models and its answers are scripted. Nothing here is evidence
// of a real Codex, account or installed host.
package handoff_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// revision is the commit the project's HEAD names.
const revision = "1111111111111111111111111111111111111111"

var proxy struct {
	once      sync.Once
	directory string
	path      string
	sha256    string
	err       error
}

func TestMain(m *testing.M) {
	// Run as a copy under that name, this binary is the owner's tunnel client.
	if filepath.Base(os.Args[0]) == tunnelName {
		os.Exit(tunnelClient())
	}
	code := m.Run()
	for _, built := range []string{proxy.directory, journeyEngine.directory} {
		if built != "" {
			_ = os.RemoveAll(built)
		}
	}
	os.Exit(code)
}

// temporary makes a directory under /tmp by its physical name: the boundary
// refuses a symbolic link, and a socket path has to be short.
func temporary(prefix string) (string, error) {
	directory, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(directory)
}

// buildProxy compiles the stand-in proxy once. A child compiles it, so this
// process never holds it open for writing while it executes it.
func buildProxy(t *testing.T) (path, digest string) {
	t.Helper()
	proxy.once.Do(func() {
		if proxy.directory, proxy.err = temporary("codex-proxy-"); proxy.err != nil {
			return
		}
		proxy.path = filepath.Join(proxy.directory, "codex")
		build := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", proxy.path, "./tests/fixtures/codex-proxy")
		build.Dir = "../../.."
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			t.Log(string(out))
			proxy.err = err
			return
		}
		if proxy.err = os.Chmod(proxy.path, 0700); proxy.err != nil {
			return
		}
		var file *os.File
		if file, proxy.err = os.Open(proxy.path); proxy.err != nil {
			return
		}
		defer file.Close()
		hash := sha256.New()
		_, proxy.err = io.Copy(hash, file)
		proxy.sha256 = hex.EncodeToString(hash.Sum(nil))
	})
	if proxy.err != nil {
		t.Fatal("stand-in proxy was not built: ", proxy.err)
	}
	return proxy.path, proxy.sha256
}

// fixture is one host: a project, the selected executable and the server behind
// its socket. It outlives every client made over it.
type fixture struct {
	server    *appServer
	selection selectionclient.Selection
	followup  selectionclient.FollowupQualification
	interrupt selectionclient.InterruptQualification
	message   selectionclient.MessageQualification
	// stall, where it is set, is waited in by the last check of the caller, once
	// that has passed.
	stall func(task.Intent)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	executable, digest := buildProxy(t)
	root, err := temporary("handoff-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	project, scratch, home := filepath.Join(root, "project"), filepath.Join(root, "scratch"), filepath.Join(root, "home")
	common := filepath.Join(project, ".git")
	// Git metadata written by hand: the boundary reads it and no Git is needed.
	for _, directory := range []string{scratch, home, filepath.Join(common, "objects"), filepath.Join(common, "refs", "heads")} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		"HEAD":            "ref: refs/heads/main\n",
		"refs/heads/main": revision + "\n",
	} {
		if err := os.WriteFile(filepath.Join(common, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Lstat(project)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	rooted := task.Root{
		Path:               project,
		Device:             strconv.FormatUint(uint64(stat.Dev), 10),
		Inode:              strconv.FormatUint(stat.Ino, 10),
		GitCommonDirectory: common,
	}
	server := &appServer{
		home:        home,
		projectID:   "stand-in-project",
		projectPath: project,
		model:       "stand-in-model",
		effort:      "high",
	}
	socket := filepath.Join(root, "codex.sock")
	serve(t, socket, server)
	granted := time.Now().Add(-time.Minute)
	selection := selectionclient.Selection{
		FullShell: true,
		Binding: task.Binding{
			Provider:     task.Codex,
			ProfileID:    "fixture-profile",
			HostID:       "fixture-host",
			ProjectID:    server.projectID,
			WorkspaceID:  "writer",
			Project:      rooted,
			Writer:       rooted,
			ModelAlias:   "selected",
			Model:        server.model,
			Effort:       server.effort,
			ConfigDigest: strings.Repeat("a", 64),
		},
		ExecutablePath:    executable,
		ExecutableSHA256:  digest,
		SocketPath:        socket,
		ExpectedCodexHome: home,
		ScratchRoot:       scratch,
		Protocol:          "codex-app-server/v2",
		SchemaSHA256:      strings.Repeat("c", 64),
		Sandbox:           "workspace-write",
		ApprovalPolicy:    "on-request",
		GrantedAt:         granted,
		ExpiresAt:         granted.Add(time.Hour),
	}
	witness := func(kind, digest string) selectionclient.FollowupSchemaWitness {
		return selectionclient.FollowupSchemaWitness{
			Kind:             kind,
			Protocol:         selection.Protocol,
			BaseSchemaSHA256: selection.SchemaSHA256,
			SchemaSHA256:     strings.Repeat(digest, 64),
		}
	}
	return &fixture{
		server:    server,
		selection: selection,
		followup: selectionclient.FollowupQualification{
			Selection: selection,
			Witness:   witness(selectionclient.FollowupSchemaKind, "e"),
		},
		interrupt: selectionclient.InterruptQualification{Selection: selection,
			Witness: selectionclient.InterruptSchemaWitness(witness(selectionclient.InterruptSchemaKind, "f"))},
		message: selectionclient.MessageQualification{Selection: selection,
			Witness: selectionclient.MessageSchemaWitness(witness(selectionclient.MessageSchemaKind, "9"))},
	}
}

// install gives the fixture its own executable, a copy of the stand-in proxy, and
// leaves it alone for longer than a boundary waits before it rests on a file.
func (f *fixture) install(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(f.selection.ExecutablePath)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(f.selection.ScratchRoot), "codex")
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	f.selection.ExecutablePath = path
	f.followup.Selection, f.interrupt.Selection, f.message.Selection = f.selection, f.selection, f.selection
	time.Sleep(2500 * time.Millisecond)
}

// client is one engine's connection to the host. Its Close proves that the proxy
// it started has exited. It is composed as boot composes one: the grant's check
// and the client come from codex.NewNative, and a selection authority
// verifies the host again on every check. The journal and parent checks of an
// engine are absent.
func (f *fixture) client(t *testing.T) (*codexclient.Client, *codexclient.Native) {
	t.Helper()
	s := f.selection
	native := codexclient.NewNative()
	published := selectionclient.AuthoritySnapshot{
		State:                      selectionclient.AuthorityReady,
		Selection:                  s,
		Approved:                   true,
		Access:                     selectionclient.WorkspaceWrite,
		HostGeneration:             1,
		ComputerGeneration:         1,
		GrantHostGeneration:        1,
		GrantComputerGeneration:    1,
		VerifiedWorkspaceID:        s.Binding.WorkspaceID,
		VerifiedComputerGeneration: 1,
		Followup:                   f.followup,
		Interrupt:                  f.interrupt,
		Message:                    f.message,
		Handoff: selectionclient.HandoffQualification{
			ExecutablePath:           s.ExecutablePath,
			ExecutableSHA256:         s.ExecutableSHA256,
			Protocol:                 s.Protocol,
			SchemaSHA256:             s.SchemaSHA256,
			HostGeneration:           1,
			ProjectBoundCreateStatus: true,
		},
	}
	authority, err := selectionclient.NewSelectionAuthority(selectionclient.SelectionAuthorityOptions{
		Selected:    published,
		Verifier:    native.Verifier(),
		Now:         time.Now,
		ReadCurrent: func(context.Context) (selectionclient.AuthoritySnapshot, error) { return published, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	handle, err := native.Clients.Open(clientport.OpenParams{
		Selection: selectionclient.ProfileSelection{
			Selection: s,
			Followup:  f.followup,
			Interrupt: f.interrupt,
			Message:   f.message,
		},
		Grant: authority.Recheck,
		Dispatch: func(ctx context.Context, intent task.Intent) error {
			err := authority.Recheck(ctx, intent.Binding)
			if f.stall != nil {
				f.stall(intent)
			}
			return err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := handle.(*codexclient.Client)
	t.Cleanup(func() { stop(t, c) })
	return c, native
}

func stop(t *testing.T, c *codexclient.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Close(ctx); err != nil {
		t.Error("the proxy's exit was not proved: ", err)
	}
}

// dispatch is one effect on the task. expected names the turn it follows.
func (f *fixture) dispatch(action task.Action, operation, message string, expected task.Reference) clientport.Dispatch {
	intent := task.Intent{
		OperationID: operation,
		TaskID:      "task-1",
		Digest:      strings.Repeat("d", 64),
		Action:      action,
		Binding:     f.selection.Binding,
		Expected:    expected,
	}
	if action != task.Create {
		intent.Parent = task.Parent{
			ThreadID: "initiator",
			TurnID:   "initiator-turn",
		}
		intent.Admission = task.AdmissionBinding{
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        intent.TaskID,
			TaskEpoch:     2,
			ParticipantID: "participant",
			TurnID:        "turn-2",
		}
	}
	return clientport.Dispatch{
		Intent:  intent,
		Message: message,
	}
}

func keep(task.Reference) error { return nil }
