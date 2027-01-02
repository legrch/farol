//go:build darwin || linux

package startup_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/server"
)

// privateDirectory is a new directory below the repository's _output/tmp, whose
// ancestors the native profile policy accepts.
func privateDirectory(t *testing.T) string {
	t.Helper()
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "_output", "tmp"))
	if err == nil {
		err = os.MkdirAll(parent, 0o700)
	}
	var root string
	if err == nil {
		root, err = os.MkdirTemp(parent, "startup-profile-")
	}
	if err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func builtEngine(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "farol")
	if out, err := exec.Command("go", "build", "-o", binary, "../../../apps/engine/cmd/farol").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	return binary
}

type startedEngine struct {
	t           *testing.T
	command     *exec.Cmd
	input       io.WriteCloser
	output      io.ReadCloser
	diagnostics bytes.Buffer
	ended       bool
}

// startEngine runs serve over a state directory with no other word about its
// profile, and greets it as a desktop that knows none.
func startEngine(t *testing.T, binary, state, home, lifetime string, flags ...string) *startedEngine {
	t.Helper()
	e := &startedEngine{t: t}
	e.command = exec.Command(binary, append([]string{"serve", "--state-directory", state, "--owner", "owner", "--home", home,
		"--host-lifetime", lifetime, "--child-launch", lifetime + "-1"}, flags...)...)
	e.command.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	e.command.Stderr = &e.diagnostics
	var err error
	if e.input, err = e.command.StdinPipe(); err == nil {
		if e.output, err = e.command.StdoutPipe(); err == nil {
			err = e.command.Start()
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !e.ended {
			_ = e.command.Process.Kill()
			_ = e.command.Wait()
		}
	})
	body, err := json.Marshal(wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       "development",
		ProfileId:     server.Unstated,
	})
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(wire.Request{
		Jsonrpc: "2.0",
		Id:      "desktop-call:c0000000-0000-4000-8000-000000000001:1",
		Method:  "core.handshake",
		Params:  wire.Call{Body: body},
	})
	if err == nil {
		// An engine that left before it read is told by its missing answer.
		_ = ipc.WriteFrame(e.input, request)
	} else {
		t.Fatal(err)
	}
	return e
}

// answer is the handshake's reply: the profile the engine serves, else the
// message of its refusal, else nothing where it left without one.
func (e *startedEngine) answer() (profileID, refusal string) {
	e.t.Helper()
	timer := time.AfterFunc(30*time.Second, func() { _ = e.command.Process.Kill() })
	defer timer.Stop()
	raw, err := ipc.ReadFrame(e.output)
	if err != nil {
		return "", ""
	}
	var response wire.Response
	if err := json.Unmarshal(raw, &response); err != nil {
		e.t.Fatal(err)
	}
	if response.Error != nil {
		return "", response.Error.Message
	}
	return response.Result.Context.ProfileId, ""
}

// stop ends the pipe, as a desktop that goes away, and waits for the engine.
func (e *startedEngine) stop() error {
	e.t.Helper()
	e.ended = true
	_ = e.input.Close()
	timer := time.AfterFunc(30*time.Second, func() { _ = e.command.Process.Kill() })
	defer timer.Stop()
	_, _ = io.Copy(io.Discard, e.output)
	return e.command.Wait()
}

func marker(t *testing.T, state string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(state, "go-core", "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func served(t *testing.T, e *startedEngine) string {
	t.Helper()
	id, refusal := e.answer()
	if id == "" {
		err := e.stop()
		t.Fatalf("not served: %q %v %s", refusal, err, e.diagnostics.String())
	}
	return id
}

func TestEngineOpensItsOwnProfile(t *testing.T) {
	binary := builtEngine(t)
	stopped := func(t *testing.T, e *startedEngine) {
		t.Helper()
		if err := e.stop(); err != nil {
			t.Fatal(err, e.diagnostics.String())
		}
	}

	t.Run("an empty state directory, and the same profile again", func(t *testing.T) {
		state, home := privateDirectory(t), privateDirectory(t)
		first := startEngine(t, binary, state, home, "host-1")
		id := served(t, first)
		stopped(t, first)
		named := marker(t, state)
		if !strings.Contains(string(named), `"profileId":"`+id+`"`) {
			t.Fatalf("serves %q over %q", id, named)
		}
		store := filepath.Join(state, "go-core", "computer", "computer-access.json")
		if _, err := os.Lstat(store); err != nil {
			t.Fatal(err)
		}
		next := startEngine(t, binary, state, home, "host-2", "--startup-mode", "fresh")
		if again := served(t, next); again != id || !bytes.Equal(named, marker(t, state)) {
			t.Fatalf("profile %q, then %q", id, again)
		}
		stopped(t, next)

		// A served profile that lost its Access Store is never given a new one.
		if err := os.Remove(store); err != nil {
			t.Fatal(err)
		}
		lost := startEngine(t, binary, state, home, "host-3", "--startup-mode", "fresh")
		if id, _ := lost.answer(); id != "" {
			t.Fatal("served over a lost store")
		}
		if err := lost.stop(); err == nil {
			t.Fatal("ended cleanly")
		}
		if _, err := os.Lstat(store); !os.IsNotExist(err) {
			t.Fatal("the lost store was made again", err)
		}
	})

	// What a start killed after the opening leaves: the profile without a store.
	t.Run("an engine killed between opening and its first store", func(t *testing.T) {
		state, home := privateDirectory(t), privateDirectory(t)
		opened, err := profile.Open(state, "computer")
		if err != nil {
			t.Fatal(err)
		}
		next := startEngine(t, binary, state, home, "host-2", "--startup-mode", "fresh")
		if id := served(t, next); id != opened.Binding.ProfileID {
			t.Fatal(id, opened.Binding.ProfileID)
		}
		stopped(t, next)
	})

	// The wait of the removal of old versions is longer than this run, so its
	// end with the engine is what is seen here.
	t.Run("the production state directory ends before the old versions go", func(t *testing.T) {
		home := privateDirectory(t)
		folder := filepath.Join(home, "Library", "Application Support", "io.github.legrch.farol")
		state := filepath.Join(folder, "farol-state")
		old := filepath.Join(folder, "installed-updates")
		for _, directory := range []string{state, old} {
			if err := os.MkdirAll(directory, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		engine := startEngine(t, binary, state, home, "host-1")
		served(t, engine)
		stopped(t, engine)
		if _, err := os.Lstat(old); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("two engines at once", func(t *testing.T) {
		for range 5 {
			state, home := privateDirectory(t), privateDirectory(t)
			engines := []*startedEngine{startEngine(t, binary, state, home, "host-a"), startEngine(t, binary, state, home, "host-b")}
			var ids []string
			var winner *startedEngine
			for _, e := range engines {
				if id, _ := e.answer(); id != "" {
					ids, winner = append(ids, id), e
				} else if err := e.stop(); err == nil || !strings.Contains(e.diagnostics.String(), "farol backend: ") {
					t.Fatal("the other left without a refusal", err, e.diagnostics.String())
				}
			}
			if len(ids) != 1 || !strings.Contains(string(marker(t, state)), ids[0]) {
				t.Fatal("winners", ids, engines[0].diagnostics.String(), engines[1].diagnostics.String())
			}
			stopped(t, winner)
		}
	})

	t.Run("a refused profile is said to the handshake, and nothing is made", func(t *testing.T) {
		state, home := privateDirectory(t), privateDirectory(t)
		if err := os.Chmod(state, 0o755); err != nil {
			t.Fatal(err)
		}
		e := startEngine(t, binary, state, home, "host-1")
		id, refusal := e.answer()
		if err := e.stop(); id != "" || refusal != "SETTINGS_UNSAFE" || err == nil ||
			e.diagnostics.String() != "farol backend: SETTINGS_UNSAFE\n" {
			t.Fatal(id, refusal, err, e.diagnostics.String())
		}
		if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	})
}
