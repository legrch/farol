//go:build darwin || linux

package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// host is one `farol run`, the host of an engine without a desktop.
type host struct {
	command *exec.Cmd
	state   string
	stderr  bytes.Buffer
	// lines are what it wrote on stdout, closed when stdout ends.
	lines  chan string
	exited chan struct{}
}

// hosting is the command of a host over state.
func (fx *fixture) hosting(state string, arguments ...string) *exec.Cmd {
	if arguments == nil {
		arguments = []string{"--state-directory", state, "--home", fx.home}
	}
	command := exec.Command(binary, append([]string{"run"}, arguments...)...)
	command.Env = append([]string{"HOME=" + fx.home, "PATH=/usr/bin:/bin"}, engineEnvironment...)
	command.Dir = fx.home
	// A group of its own, as a terminal gives the command it runs.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return command
}

// host starts a host and, at the test's end, leaves none and no engine.
func (fx *fixture) host(t *testing.T, state string, more ...string) *host {
	t.Helper()
	command := fx.hosting(state)
	command.Args = append(command.Args, more...)
	h := &host{
		command: command,
		state:   state,
		lines:   make(chan string, 16),
		exited:  make(chan struct{}),
	}
	h.command.Stderr = &h.stderr
	receive, send, err := os.Pipe()
	must(t, err)
	h.command.Stdout = send
	must(t, h.command.Start())
	must(t, send.Close())
	go func() {
		defer close(h.lines)
		defer receive.Close()
		for scanner := bufio.NewScanner(receive); scanner.Scan(); {
			h.lines <- scanner.Text()
		}
	}()
	go func() { _ = h.command.Wait(); close(h.exited) }()
	t.Cleanup(func() {
		select {
		case <-h.exited:
		default:
			_ = h.command.Process.Kill()
			<-h.exited
		}
		for _, pid := range engines(t, state) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return h
}

// serving reads the one line that says the engine serves and returns the profile.
func (h *host) serving(t *testing.T) string {
	t.Helper()
	select {
	case line, open := <-h.lines:
		var said struct {
			Schema    int
			Status    string
			ProfileID string
			BuildID   string
		}
		if !open {
			<-h.exited
			t.Fatalf("the host left without serving: %s", h.stderr.String())
		}
		must(t, json.Unmarshal([]byte(line), &said))
		want := `{"schema":1,"status":"serving","profileId":"` + said.ProfileID + `","buildId":"` + buildID + `"}`
		if line != want || said.ProfileID == "" {
			t.Fatalf("the line is %s", line)
		}
		return said.ProfileID
	case <-time.After(answerBound):
		t.Fatal("the host does not serve")
		return ""
	}
}

// left waits for the host, which must have written nothing more on stdout, and
// requires its exit code and, on failure, its one line of its own.
func (h *host) left(t *testing.T, code int, word string) {
	t.Helper()
	select {
	case <-h.exited:
	case <-time.After(2 * answerBound):
		t.Fatal("the host does not leave")
	}
	if got := h.command.ProcessState.ExitCode(); got != code {
		t.Fatalf("exit %v, want %d: %s", h.command.ProcessState, code, h.stderr.String())
	}
	for line := range h.lines {
		t.Fatalf("stdout had also %q", line)
	}
	said := []string{}
	for line := range strings.Lines(h.stderr.String()) {
		if strings.HasPrefix(line, "farol run: ") {
			said = append(said, strings.TrimSuffix(line, "\n"))
		}
	}
	want := []string{}
	if word != "" {
		want = []string{"farol run: " + word}
	}
	if !slices.Equal(said, want) {
		t.Fatalf("the host said %q, want %q: %s", said, want, h.stderr.String())
	}
}

func (h *host) signal(t *testing.T, signal syscall.Signal) {
	t.Helper()
	must(t, h.command.Process.Signal(signal))
}

// stop is the orderly end.
func (h *host) stop(t *testing.T) {
	t.Helper()
	h.signal(t, syscall.SIGTERM)
	h.left(t, 0, "")
	vacated(t, h.state)
}

// engines are the processes that serve state.
func engines(t *testing.T, state string) []int {
	t.Helper()
	out, err := exec.Command("ps", "-A", "-ww", "-o", "pid=,stat=,args=").Output()
	must(t, err)
	found := []int{}
	for line := range strings.Lines(string(out)) {
		if pid, serves := servesState(line, state); serves {
			found = append(found, pid)
		}
	}
	return found
}

// servesState reads one line of ps, "pid stat args", and reports whether it is
// this test's binary serving exactly state, whose directory no other test has.
func servesState(line, state string) (pid int, serves bool) {
	id, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
	stat, args, _ := strings.Cut(strings.TrimSpace(rest), " ")
	pid, err := strconv.Atoi(id)
	args, ours := strings.CutPrefix(strings.TrimSpace(args), binary+" serve --startup-mode=fresh ")
	return pid, err == nil && ours && !strings.HasPrefix(stat, "Z") && strings.Contains(args, " --state-directory="+state+" --owner=")
}

func TestOnlyTheEngineOfTheStateIsFound(t *testing.T) {
	const flags = " serve --startup-mode=fresh --host-lifetime=a --child-launch=b --state-directory="
	for line, want := range map[string]bool{
		" 12 Ss   " + binary + flags + "/a b/state --owner=o --home=/h\n":  true,
		" 12 Z    " + binary + flags + "/a b/state --owner=o --home=/h\n":  false,
		" 12 Ss   " + binary + flags + "/a b/state2 --owner=o --home=/h\n": false,
		" 12 Ss   /other" + flags + "/a b/state --owner=o --home=/h\n":     false,
	} {
		if pid, serves := servesState(line, "/a b/state"); serves != want || pid != 12 {
			t.Errorf("%q: %d %t", line, pid, serves)
		}
	}
}

// The first signal ends the engine also while nobody takes the line that says it
// serves: stdout is a pipe that is full and stays open.
func TestHostWithABlockedReaderEndsAtTheFirstSignal(t *testing.T) {
	fx := newFixture(t)
	state := fx.empty(t)
	receive, send, err := os.Pipe()
	must(t, err)
	defer receive.Close()
	must(t, send.SetWriteDeadline(time.Now().Add(200*time.Millisecond)))
	for err = nil; err == nil; {
		_, err = send.Write(make([]byte, 1))
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	h := &host{
		command: fx.hosting(state),
		state:   state,
		lines:   make(chan string),
		exited:  make(chan struct{}),
	}
	close(h.lines)
	h.command.Stdout, h.command.Stderr = send, &h.stderr
	must(t, h.command.Start())
	must(t, send.Close())
	go func() { _ = h.command.Wait(); close(h.exited) }()
	t.Cleanup(func() { _ = h.command.Process.Kill(); <-h.exited })
	for deadline := time.Now().Add(answerBound); len(engines(t, state)) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no engine")
		}
	}
	// It served by now, or is still starting: the end is orderly either way.
	time.Sleep(time.Second)
	h.stop(t)
}

// vacated waits until no process serves state.
func vacated(t *testing.T, state string) {
	t.Helper()
	for deadline := time.Now().Add(answerBound); len(engines(t, state)) != 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("an engine is left:", engines(t, state))
		}
	}
}

// only is the one engine of state.
func only(t *testing.T, state string) int {
	t.Helper()
	found := engines(t, state)
	if len(found) != 1 {
		t.Fatal("engines:", found)
	}
	return found[0]
}

// empty is a new state directory with nothing in it.
func (fx *fixture) empty(t *testing.T) string {
	t.Helper()
	state := filepath.Join(fx.root, "hosted")
	must(t, os.Mkdir(state, 0700))
	return state
}

// entries is every file below a directory with its mode and bytes, and no
// directory: a refused engine may leave an empty one of its own.
func entries(t *testing.T, root string) []string {
	t.Helper()
	found := []string{}
	must(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var content []byte
		if info.Mode().IsRegular() {
			content, err = os.ReadFile(path)
		}
		found = append(found, path+" "+info.Mode().String()+" "+string(content))
		return err
	}))
	return found
}

// A first run makes the profile of an empty directory, and the next one opens
// the same profile.
func TestHostServesAndEndsInOrder(t *testing.T) {
	fx := newFixture(t)
	state := fx.empty(t)
	first := fx.host(t, state)
	profile := first.serving(t)
	only(t, state)
	first.stop(t)
	second := fx.host(t, state)
	if again := second.serving(t); again != profile {
		t.Fatalf("another profile: %s, then %s", profile, again)
	}
	second.stop(t)
}

// The profile a host left opens as the desktop opens one, and a host opens the
// one a desktop left.
func TestHostAndDesktopTakeTurns(t *testing.T) {
	fx := newFixture(t)
	for range 2 {
		h := fx.host(t, fx.state)
		if got := h.serving(t); got != profileID {
			t.Fatal(got)
		}
		h.stop(t)
		fx.before = dirty // a fresh session, as the desktop starts one
		e := fx.start(t)
		closing := true
		e.ok("operation.log.flush", wire.OperationLogFlushRequest{
			Writer:  "desktop",
			Closing: &closing,
		}, "")
		if closed := data[wire.CoreFreshClosed](t, "CoreFreshClosed", e.ok("core.fresh.close", wire.Empty{}, "close-desktop")); !closed.Drained {
			t.Fatal("not drained")
		}
		e.ended = true
		must(t, e.input.Close())
		select {
		case <-e.exited:
			must(t, e.exit)
		case <-time.After(answerBound):
			t.Fatal("the engine did not stop")
		}
	}
}

func TestHostIsRefusedOverADirectoryInUse(t *testing.T) {
	fx := newFixture(t)
	first := fx.host(t, fx.state)
	first.serving(t)
	serving := only(t, fx.state)
	// What the first still writes of its own start settles before the look.
	before := entries(t, fx.state)
	for deadline := time.Now().Add(answerBound); ; {
		time.Sleep(time.Second)
		next := entries(t, fx.state)
		if slices.Equal(before, next) {
			break
		}
		if before = next; time.Now().After(deadline) {
			t.Fatal("the profile does not settle")
		}
	}
	second := fx.host(t, fx.state)
	second.left(t, 1, "FRESH_SESSION_CLAIM_BUSY")
	if after := entries(t, fx.state); !slices.Equal(before, after) {
		t.Fatal("the refused host changed the profile")
	}
	if only(t, fx.state) != serving {
		t.Fatal("the first engine is another")
	}
	first.stop(t)
}

func TestAKilledHostTakesItsEngineAlong(t *testing.T) {
	fx := newFixture(t)
	first := fx.host(t, fx.state)
	first.serving(t)
	only(t, fx.state)
	first.signal(t, syscall.SIGKILL)
	<-first.exited
	vacated(t, fx.state)
	next := fx.host(t, fx.state)
	next.serving(t)
	next.stop(t)
}

func TestAKilledEngineEndsItsHost(t *testing.T) {
	fx := newFixture(t)
	first := fx.host(t, fx.state)
	first.serving(t)
	must(t, syscall.Kill(only(t, fx.state), syscall.SIGKILL))
	first.left(t, 1, "RUN_ENGINE_ENDED")
	next := fx.host(t, fx.state)
	next.serving(t)
	next.stop(t)
}

// Ctrl-C in a terminal signals the host's whole group, which the engine is not
// part of: the host ends it in order.
func TestHostEndsInOrderAtCtrlC(t *testing.T) {
	fx := newFixture(t)
	h := fx.host(t, fx.state)
	h.serving(t)
	engine := only(t, fx.state)
	group, err := syscall.Getpgid(engine)
	must(t, err)
	if group != engine {
		t.Fatal("the engine is in another's group:", group)
	}
	must(t, syscall.Kill(-h.command.Process.Pid, syscall.SIGINT))
	h.left(t, 0, "")
	vacated(t, fx.state)
}

// An engine waits for a predecessor that holds the store, so the test holds it:
// the signal surely comes before the engine serves.
func TestHostSignalledBeforeItServesLeavesNothing(t *testing.T) {
	fx := newFixture(t)
	first := fx.host(t, fx.state)
	first.serving(t)
	first.stop(t)
	lock, err := os.OpenFile(filepath.Join(fx.profile, "computer", "computer-access.lock"), os.O_RDWR, 0)
	must(t, err)
	defer lock.Close()
	must(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	h := fx.host(t, fx.state)
	for deadline := time.Now().Add(answerBound); len(engines(t, fx.state)) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no engine")
		}
	}
	h.signal(t, syscall.SIGTERM)
	// The engine gives its predecessor five seconds; the store is free again well
	// within them, and the engine finds its input ended.
	time.Sleep(500 * time.Millisecond)
	must(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_UN))
	h.left(t, 0, "")
	vacated(t, fx.state)
	next := fx.host(t, fx.state)
	next.serving(t)
	next.stop(t)
}

// connectable is a profile whose owner approved and checked a folder, saved a
// connector in the desktop and quit, leaving it stopped.
func connectable(t *testing.T) (*fixture, tunnel) {
	t.Helper()
	fx := newFixture(t)
	fx.write(t, "workspace/notes.md", "engine notes\n")
	client := fx.standIn(t)
	fx.before = dirty // a fresh session, as the desktop starts one
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("check", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
		Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	e.quitsFresh(client)
	gone(t, fx.runs(t)[0])
	return fx, client
}

// The model reads a file of the approved folder while no desktop runs, and the
// end of the host leaves neither a client nor an MCP process.
func TestHostServesTheToolsOfTheSavedConnector(t *testing.T) {
	fx, client := connectable(t)
	plain := fx.host(t, fx.state)
	plain.serving(t)
	plain.stop(t)
	if ran := fx.runs(t); len(ran) != 1 {
		t.Fatal("a host that was not asked to connect ran a client:", ran)
	}
	fx.write(t, "home/"+mcpName, "")
	h := fx.host(t, fx.state, "--connect")
	h.serving(t)
	ran := fx.runs(t)
	if len(ran) != 2 {
		t.Fatal("the client ran", len(ran), "times")
	}
	model := fx.model(t, nil)
	if text, refused := model.tool(2, "computer_workspace_read", map[string]any{
		"workspaceId":  fx.folder,
		"relativePath": "notes.md",
	}); refused || !strings.Contains(text, "engine notes") {
		t.Fatal(text, refused)
	}
	h.stop(t)
	gone(t, ran[1])
	model.ended()

	// The desktop finds a connector that was stopped in order, and starts it.
	must(t, os.Remove(filepath.Join(fx.home, mcpName)))
	fx.before = dirty
	e := fx.start(t)
	e.push(client, false)
	e.ok("computer.settings.document.publish", wire.Empty{}, "publish-after")
	if got := e.starts("start", "after"); got != "done" {
		t.Fatal(got)
	}
	e.quitsFresh(client)
}

// The saved client is gone, as that of an app that was removed: the start names
// its cause, and another client is run where the owner names one.
func TestHostRunsTheClientItIsGiven(t *testing.T) {
	fx, saved := connectable(t)
	other := fx.copies(t, "elsewhere")
	must(t, os.Remove(saved.executable.Path))
	without := fx.host(t, fx.state, "--connect")
	without.left(t, 1, "TUNNEL_CLIENT_EXECUTABLE_UNSAFE")
	vacated(t, fx.state)
	h := fx.host(t, fx.state, "--connect", "--tunnel-client", other.executable.Path)
	h.serving(t)
	if ran := fx.runs(t); len(ran) != 2 {
		t.Fatal("the clients ran", len(ran), "times")
	}
	h.stop(t)
	gone(t, fx.runs(t)[1])
}

// A signal while the client is not ready yet ends the start and the client: the
// host's stop is behind no start.
func TestHostSignalledWhileItsConnectorStartsLeavesNothing(t *testing.T) {
	fx, _ := connectable(t)
	fx.write(t, "home/"+holdName, "")
	h := fx.host(t, fx.state, "--connect")
	until(t, "the client under way", func() bool { return len(fx.runs(t)) == 2 })
	h.stop(t)
	gone(t, fx.runs(t)[1])
}

func (fx *fixture) checkedFolder(t *testing.T) bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.state, "config.json"))
	must(t, err)
	var held struct {
		Computer struct {
			Workspaces []struct {
				AccessCheck *struct{} `json:"accessCheck"`
			} `json:"workspaces"`
		} `json:"computer"`
	}
	must(t, json.Unmarshal(raw, &held))
	if len(held.Computer.Workspaces) != 1 {
		t.Fatalf("the approved folders: %s", raw)
	}
	return held.Computer.Workspaces[0].AccessCheck != nil
}

func TestTheFirstLaunchStartWithdrawsAVanishedFolder(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	if runtime.GOOS == "linux" {
		allowCommands(e)
	} else {
		e.authority("verify-folder", wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + fx.folder + `"}`,
			Verify: &wire.ComputerAuthorityVerify{WorkspaceId: fx.folder}})
	}
	e.push(fx.standIn(t), false)
	if !fx.checkedFolder(t) {
		t.Fatal("the folder was never checked")
	}
	must(t, os.Rename(fx.workspace, fx.workspace+"-gone"))
	got := e.starts("launch", "first")
	if fx.checkedFolder(t) {
		t.Fatal("the first launch kept the vanished folder's check", got)
	}
	e.end(t)
}

// A key file that was not there at one start is found again at the next one, and
// a folder that is gone loses its check: both as at a launch of the desktop.
func TestHostSettlesWhatChangedWhileNothingRan(t *testing.T) {
	fx, _ := connectable(t)
	file := filepath.Join(filepath.Dir(fx.state), "farol-private", "secure-mcp-connector", "control-plane-api-key")
	must(t, os.Rename(file, file+".away"))
	without := fx.host(t, fx.state, "--connect")
	without.left(t, 1, "CONNECTOR_CREDENTIAL_REQUIRED")
	vacated(t, fx.state)
	must(t, os.Rename(file+".away", file))

	if !fx.checkedFolder(t) {
		t.Fatal("the approved folder was never checked")
	}
	must(t, os.Rename(fx.workspace, fx.workspace+"-moved"))
	h := fx.host(t, fx.state, "--connect")
	h.serving(t)
	h.stop(t)
	if fx.checkedFolder(t) {
		t.Fatal("a folder that is gone kept its check")
	}
}

// Nobody waits beside a host for a connector that will not come.
func TestHostWithoutAConnectorToStartLeaves(t *testing.T) {
	fx := newFixture(t)
	h := fx.host(t, fx.empty(t), "--connect")
	h.left(t, 1, "CONNECTOR_CONFIGURE_FAILED")
	vacated(t, h.state)
}

func TestHostRefusesWithoutMakingAnything(t *testing.T) {
	fx := newFixture(t)
	missing := filepath.Join(fx.root, "missing")
	fx.write(t, "newer/go-core/profile.json", `{"schema":"farol-native-profile/3"}`)
	newer := filepath.Join(fx.root, "newer")
	before := entries(t, fx.root)
	for name, c := range map[string]struct {
		args []string
		code int
		word string
	}{
		"no flag":       {[]string{}, 2, "RUN_ARGUMENTS_INVALID"},
		"an owner":      {[]string{"--state-directory", fx.state, "--owner", "o"}, 2, "RUN_ARGUMENTS_INVALID"},
		"relative path": {[]string{"--state-directory", "state"}, 2, "RUN_ARGUMENTS_INVALID"},
		"missing":       {[]string{"--state-directory", missing}, 1, "native_profile_storage_invalid"},
		"newer":         {[]string{"--state-directory", newer}, 1, "FAROL_PROFILE_NEWER_THAN_BUILD"},
	} {
		command := fx.hosting("", c.args...)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		err := command.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != c.code || stdout.Len() != 0 || !strings.HasSuffix(stderr.String(), "farol run: "+c.word+"\n") || strings.Count(stderr.String(), "farol run: ") != 1 {
			t.Error(name, err, stdout.String(), stderr.String())
		}
	}
	if after := entries(t, fx.root); !slices.Equal(before, after) {
		t.Error("something was made", after)
	}
}

// The line that says the engine serves cannot be written: the host must still
// end its engine, not die of the broken pipe.
func TestHostWithoutAReaderEndsItsEngine(t *testing.T) {
	fx := newFixture(t)
	command := fx.hosting(fx.state)
	receive, send, err := os.Pipe()
	must(t, err)
	must(t, receive.Close())
	var stderr bytes.Buffer
	command.Stdout, command.Stderr = send, &stderr
	err = command.Run()
	must(t, send.Close())
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.HasSuffix(stderr.String(), "farol run: RUN_OUTPUT_UNWRITTEN\n") {
		t.Fatal(err, stderr.String())
	}
	vacated(t, fx.state)
	next := fx.host(t, fx.state)
	next.serving(t)
	next.stop(t)
}
