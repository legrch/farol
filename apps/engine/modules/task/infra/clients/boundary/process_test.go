//go:build darwin || linux

package boundary

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/tests/support/proxyfixture"
)

// A real selection under one synthetic root. Verify reads physical metadata
// only; the image is launched only if the scratch pin fails to refuse it. The
// root is kept as evidence while the returned flag is set.
func pinnedScratchSelection(t *testing.T) (selectionclient.Selection, *bool) {
	t.Helper()
	root, err := os.MkdirTemp(proxyfixture.TemporaryRoot, "farol-pin-")
	if err != nil {
		t.Fatal(err)
	}
	retain := new(bool)
	t.Cleanup(func() {
		if *retain {
			t.Log("child outcome unknown; retained", root)
			return
		}
		_ = os.RemoveAll(root)
	})
	s := testSelection()
	s.ScratchRoot, s.ExecutablePath = filepath.Join(root, "s"), filepath.Join(root, "proxy")
	s.SocketPath, s.ExpectedCodexHome = filepath.Join(root, "p.sock"), filepath.Join(root, "unused-home")
	repo := filepath.Join(root, "repo")
	for _, dir := range []string{s.ScratchRoot, filepath.Join(repo, ".git", "objects"), filepath.Join(repo, ".git", "refs")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/unborn\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, stat, err := filesystemclient.Metadata(repo)
	if err != nil {
		t.Fatal(err)
	}
	s.Binding.Project = task.Root{
		Path:               repo,
		Device:             strconv.FormatUint(uint64(stat.Dev), 10),
		Inode:              strconv.FormatUint(stat.Ino, 10),
		GitCommonDirectory: filepath.Join(repo, ".git"),
	}
	s.Binding.Writer = s.Binding.Project
	if err := os.WriteFile(s.ExecutablePath, []byte(proxyfixture.Image), 0700); err != nil {
		t.Fatal(err)
	}
	s.ExecutableSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(proxyfixture.Image)))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{
		Name: s.SocketPath,
		Net:  "unix",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, stat, err = filesystemclient.Metadata(s.ScratchRoot)
	if err != nil {
		t.Fatal(err)
	}
	s.ScratchDevice, s.ScratchInode = uint64(stat.Dev), stat.Ino
	return s, retain
}

// Err runs a step at one exact consultation of the context.
type steppingContext struct {
	context.Context
	calls int
	at    int
	step  func()
}

func (c *steppingContext) Err() error {
	c.calls++
	if c.calls == c.at {
		c.step()
	}
	return nil
}

// A child that ended by itself is collected before the collector says so. Close
// in between has nothing to signal, and only the observed exit makes it known.
func TestNativeProcessCloseOfAChildThatHasJustEnded(t *testing.T) {
	for _, exited := range []bool{true, false} {
		cmd := exec.Command("/bin/sh", "-c", "exit 0")
		stdin, inErr := cmd.StdinPipe()
		stdout, outErr := cmd.StdoutPipe()
		stderr, diagnosticErr := cmd.StderrPipe()
		if err := errors.Join(inErr, outErr, diagnosticErr); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		p := &nativeProcess{
			cmd:    cmd,
			stdin:  stdin,
			stdout: stdout,
			stderr: stderr,
			done:   make(chan struct{}),
		}
		if err := p.Close(); err != nil {
			t.Fatal("a child that had ended was read as a refused signal", err)
		}
		p.exited = exited
		close(p.done)
		if err := p.Wait(context.Background()); errors.Is(err, domain.ErrUnknown) == exited {
			t.Fatal("exit was read as", err, "with exit", exited)
		}
	}
}

// paddedSelection is a pinned selection whose executable is large enough that
// reading it shows in how often a verification consults its context: hashing
// consults it once for every 32 KiB.
func paddedSelection(t *testing.T) (selectionclient.Selection, *bool) {
	t.Helper()
	s, retain := pinnedScratchSelection(t)
	image := []byte(proxyfixture.Image + strings.Repeat("#", 1<<20))
	if err := os.WriteFile(s.ExecutablePath, image, 0700); err != nil {
		t.Fatal(err)
	}
	s.ExecutableSHA256 = fmt.Sprintf("%x", sha256.Sum256(image))
	return s, retain
}

// consulted verifies s and counts how often the context was asked.
func consulted(t *testing.T, b Boundary, s selectionclient.Selection) int {
	t.Helper()
	probe := &steppingContext{Context: context.Background()}
	if err := b.Verify(probe, s); err != nil {
		t.Fatal(err)
	}
	return probe.calls
}

// settle waits until the files written so far can be rested on.
func settle() { time.Sleep(Settled + 500*time.Millisecond) }

func testSelection() selectionclient.Selection {
	start := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	return selectionclient.Selection{
		FullShell: true,
		Binding: task.Binding{
			Provider:    task.Codex,
			ProfileID:   "fixture-profile",
			HostID:      "selected-host",
			ProjectID:   "saved-project",
			WorkspaceID: "writer",
			Project: task.Root{
				Path:               "/fixture/project",
				Device:             "1",
				Inode:              "10",
				GitCommonDirectory: "/fixture/project/.git",
			},
			Writer: task.Root{
				Path:               "/fixture/writer",
				Device:             "1",
				Inode:              "11",
				GitCommonDirectory: "/fixture/project/.git",
			},
			ModelAlias:   "selected",
			Model:        "fixture-model",
			Effort:       "high",
			ConfigDigest: strings.Repeat("a", 64),
		},
		ExecutablePath:    "/fixture/bin/codex",
		ExecutableSHA256:  strings.Repeat("b", 64),
		SocketPath:        "/fixture/codex.sock",
		ExpectedCodexHome: "/fixture/provider-home",
		ScratchRoot:       "/fixture/scratch",
		Protocol:          "codex-app-server/v2",
		SchemaSHA256:      strings.Repeat("c", 64),
		Sandbox:           "workspace-write",
		ApprovalPolicy:    "never",
		GrantedAt:         start,
		ExpiresAt:         start.Add(time.Hour),
	}
}
