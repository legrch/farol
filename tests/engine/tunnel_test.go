//go:build darwin || linux

package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// standInName is the file name the test binary is copied under to stand in for
// the vendor's tunnel-client.
const standInName = "tunnel-client"

// standInPrefix is before the process ID in the instance a stand-in reports.
const standInPrefix = "stand-in-"

// holdName is the file in HOME that keeps the stand-in from publishing its
// health, unreadyName the one that keeps a published stand-in from getting
// ready, failName the one that names the client's command which ends badly, the
// writing of its profile where it is empty, sickName the one that makes checking
// it end badly, deafName
// the one that makes a stand-in ignore TERM, and childName the one for which a
// running stand-in leaves a child behind that lives as long as the file stands.
const (
	holdName    = "hold-client"
	unreadyName = "unready-client"
	failName    = "fail-profile"
	sickName    = "fail-doctor"
	deafName    = "deaf-client"
	commandName = "held-command"
	childName   = "keep-child"
)

// childCommand is the mode of the stand-in's child, childReady the file beside
// childName that stands while the child holds the client's lock.
const (
	childCommand = "child"
	childReady   = childName + ".ready"
)

// clientLock is the descriptor of its lock that the engine gives a client.
const clientLock = 4

// leavesChild starts, once a test asks for it, a child outside the client's
// group that inherited its lock.
func leavesChild() {
	for {
		if _, err := os.Lstat(filepath.Join(os.Getenv("HOME"), childName)); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Only the copy on the child's own descriptor reaches it.
	syscall.CloseOnExec(clientLock)
	child := exec.Command(os.Args[0], childCommand)
	child.ExtraFiles = []*os.File{os.NewFile(clientLock, "client-lock")}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		noted("no child: " + err.Error() + "\n")
		return
	}
	_ = child.Wait()
}

// clientChild holds what it inherited until childName is gone.
func clientChild() int {
	home := os.Getenv("HOME")
	ready := filepath.Join(home, childReady)
	if os.WriteFile(ready, nil, 0600) != nil {
		return 1
	}
	for {
		if _, err := os.Lstat(filepath.Join(home, childName)); err != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if os.NewFile(3, "client-lock").Close() != nil || os.Remove(ready) != nil {
		return 1
	}
	return 0
}

// tunnelClient stands in for the tunnel-client: the three commands the engine
// runs, the health file and the readiness endpoint on loopback. It reaches no
// service. Each run notes its command and the names of its environment in HOME.
func tunnelClient() int {
	if len(os.Args) == 2 && os.Args[1] == childCommand {
		return clientChild()
	}
	var names []string
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		names = append(names, name)
	}
	slices.Sort(names)
	if len(os.Args) < 2 || !noted(strings.Join(os.Args[1:], " ")+"\n"+"environment "+strings.Join(names, ",")+"\n") {
		return 1
	}
	// A test holds one of the client's commands by naming it in this file.
	for {
		held, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), commandName))
		if err != nil || string(held) != os.Args[1] {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// What a client is asked before it is saved, in its own directory and with no
	// HOME.
	if os.Getenv("HOME") == "" {
		fmt.Println(map[bool]string{
			true:  "tunnel-client version 1.0.0",
			false: strings.Join(clientFlags, " "),
		}[os.Args[1] == "--version"])
		return 0
	}
	// A test makes one of the client's commands end by naming it in the first of
	// these files, and its check by making the second.
	if failed, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), failName)); err == nil {
		if string(failed) == os.Args[1] || len(failed) == 0 && os.Args[1] == "init" {
			return 1
		}
	}
	if _, err := os.Lstat(filepath.Join(os.Getenv("HOME"), sickName)); err == nil && os.Args[1] == "doctor" {
		return 1
	}
	if os.Args[1] != "run" {
		return 0
	}
	if _, err := os.Lstat(filepath.Join(os.Getenv("HOME"), deafName)); err == nil {
		signal.Ignore(syscall.SIGTERM)
	}
	flags := map[string]string{}
	for i := 2; i+1 < len(os.Args); i += 2 {
		flags[os.Args[i]] = os.Args[i+1]
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	if !noted("listens http://" + listener.Addr().String() + "\n") {
		return 1
	}
	// A test holds a start under way by this file.
	for {
		if _, err := os.Lstat(filepath.Join(os.Getenv("HOME"), holdName)); err != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The engine refuses an empty health file, so it appears whole.
	written := flags["--health.url-file"] + ".new"
	if os.WriteFile(flags["--pid.file"], []byte("stand-in"), 0600) != nil || os.WriteFile(written, []byte("http://"+listener.Addr().String()), 0600) != nil ||
		os.Rename(written, flags["--health.url-file"]) != nil {
		return 1
	}
	go leavesChild()
	if !servesMCP() {
		return 1
	}
	started := time.Now()
	_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.String() {
		case "/readyz":
			if _, err := os.Lstat(filepath.Join(os.Getenv("HOME"), unreadyName)); err == nil {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		case "/health?details=true":
			_ = json.NewEncoder(w).Encode(report(standInPrefix+strconv.Itoa(os.Getpid()), started))
		case "/metrics":
			fmt.Fprintf(w, "commands_poll_cycles_total 3\ncommands_poll_errors_total 1\ncommands_poll_last_successful_timestamp_seconds %d\n", started.Unix())
		default:
			http.NotFound(w, r)
		}
	}))
	return 0
}

// clientFlags are those that the engine's check looks for in the help texts.
var clientFlags = []string{"--profile", "--profile-dir", "--tunnel-id", "--control-plane-api-key-ref", "--health-listen-addr", "--mcp-command",
	"--json", "--explain", "--health.listen-addr", "--health.url-file", "--pid.file"}

// mcpName is the file in HOME that makes a running stand-in run its MCP command
// for a test, bridgesPrefix the line of its log that names where.
const (
	mcpName       = "mcp-client"
	bridgesPrefix = "bridges "
)

// servesMCP does, once a test asks for it, what the vendor's client does with
// the command it was configured with: it gives the line to a shell and speaks
// to it over stdio. A test connects on loopback and is given those streams. The
// command gets a process group of its own, so that ending the client's group
// does not end it: only the end of its streams or of the engine does.
func servesMCP() bool {
	home := os.Getenv("HOME")
	if _, err := os.Lstat(filepath.Join(home, mcpName)); err != nil {
		return true
	}
	log, err := os.ReadFile(filepath.Join(home, "tunnel-client.log"))
	if err != nil {
		return false
	}
	var line string
	for noted := range strings.Lines(string(log)) {
		if _, after, found := strings.Cut(strings.TrimSuffix(noted, "\n"), " --mcp-command "); found {
			line = after
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil || line == "" || !noted(bridgesPrefix+listener.Addr().String()+"\n") {
		return false
	}
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		command := exec.Command("/bin/sh", "-c", line)
		// Nothing to find Electron, node or anything else by.
		command.Env = []string{"HOME=" + home, "PATH=/nonexistent"}
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		input, inputErr := command.StdinPipe()
		output, outputErr := command.StdoutPipe()
		if inputErr != nil || outputErr != nil || command.Start() != nil {
			noted("no MCP command\n")
			return
		}
		go func() {
			_, _ = io.Copy(input, connection)
			_ = input.Close()
		}()
		_, _ = io.Copy(connection, output)
		_ = command.Wait()
	}()
	return true
}

// report is the health of a client whose last poll succeeded at its start.
func report(instance string, started time.Time) map[string]any {
	at := started.UTC().Format("2006-01-02T15:04:05.000Z")
	return map[string]any{
		"schema_version": 1,
		"live":           true,
		"ready":          true,
		"snapshot_at":    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"runtime":        map[string]any{"instance_id": instance, "started_at": at, "lifecycle": "running"},
		"components": map[string]any{"control-plane": map[string]any{
			"status":      "ok",
			"state":       "polling",
			"limited":     false,
			"observed_at": at,
			"details": map[string]any{
				"last_attempt":             at,
				"last_success":             at,
				"consecutive_failures":     0,
				"current_poll_age_seconds": 0,
				"configured_wait_seconds":  30,
				"effective_wait_seconds":   30,
				"deadline_seconds":         45,
			},
		}},
	}
}

// noted appends to the stand-in's own log.
func noted(text string) bool {
	note, err := os.OpenFile(filepath.Join(os.Getenv("HOME"), "tunnel-client.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	_, err = note.WriteString(text)
	return errors.Join(err, note.Close()) == nil
}

// tunnel is the desktop's side of the connector's tunnel over the stand-in.
type tunnel struct {
	host       wire.ComputerTunnelHost
	executable wire.ComputerTunnelExecutable
}

// contracts are the launch files the clients were given, in their order.
func (fx *fixture) contracts(t *testing.T) (files []string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.home, "tunnel-client.log"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	for _, named := range launchFile.FindAllStringSubmatch(string(raw), -1) {
		files = append(files, named[1])
	}
	return files
}

// launchFile is the MCP process's argument in the client's command line.
var launchFile = regexp.MustCompile(`'--launch-contract' '([^']+)'`)

// standIn places the stand-in below the fixture, once, and names the tunnel's
// host.
func (fx *fixture) standIn(t *testing.T) tunnel {
	t.Helper()
	if fx.client == nil {
		copied := fx.copies(t, "bin")
		fx.client = &copied
	}
	return *fx.client
}

// copies stands a copy of the test binary in that directory of the fixture, as
// the desktop's client at another path.
func (fx *fixture) copies(t *testing.T, into string) tunnel {
	t.Helper()
	for _, directory := range []string{into, "tmp"} {
		must(t, os.MkdirAll(filepath.Join(fx.root, directory), 0700))
	}
	source, err := os.Open(os.Args[0])
	must(t, err)
	defer source.Close()
	path := filepath.Join(fx.root, into, standInName)
	sum := sha256.New()
	// No process may be forked while the copy is open for writing: it would
	// inherit the descriptor and Linux would refuse to run the copy.
	syscall.ForkLock.RLock()
	copied, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err == nil {
		_, err = io.Copy(io.MultiWriter(copied, sum), source)
		err = errors.Join(err, copied.Close())
	}
	syscall.ForkLock.RUnlock()
	must(t, err)
	return tunnel{host: wire.ComputerTunnelHost{
		Root: filepath.Join(fx.state, "tunnel"),
		Home: fx.home,
		Temp: filepath.Join(fx.root, "tmp"),
	},
		executable: wire.ComputerTunnelExecutable{
			Path:   path,
			Sha256: hex.EncodeToString(sum.Sum(nil)),
		}}
}

func (e *engine) observe(query wire.ComputerTunnelObserve) wire.ComputerTunnelObservation {
	e.t.Helper()
	return data[wire.ComputerTunnelObservation](e.t, "ComputerTunnelObservation", e.ok("computer.tunnel.observe", query, ""))
}

// gone requires that the client's process no longer listens.
func gone(t *testing.T, base string) {
	t.Helper()
	address, listens := strings.CutPrefix(base, "http://")
	if !listens {
		t.Fatalf("no address: %q", base)
	}
	for deadline := time.Now().Add(answerBound); ; time.Sleep(20 * time.Millisecond) {
		conn, err := net.DialTimeout("tcp", address, time.Second)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("the tunnel client outlived its engine")
		}
	}
}
