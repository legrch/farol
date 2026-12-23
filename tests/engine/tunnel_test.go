//go:build darwin || linux

package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// standInName is the file name the test binary is copied under to stand in for
// the vendor's tunnel-client.
const standInName = "tunnel-client"

// holdName is the file in HOME that keeps the stand-in from getting ready.
const holdName = "hold-client"

// tunnelClient stands in for the tunnel-client: the three commands the engine
// runs, the health file and the readiness endpoint on loopback. It reaches no
// service. Each run notes its command and the names of its environment in HOME.
func tunnelClient() int {
	var names []string
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		names = append(names, name)
	}
	slices.Sort(names)
	if len(os.Args) < 2 || !noted(strings.Join(os.Args[1:], " ")+"\n"+"environment "+strings.Join(names, ",")+"\n") {
		return 1
	}
	if os.Args[1] != "run" {
		return 0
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
	_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
		}
	}))
	return 0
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

// standIn places the stand-in below the fixture and names the tunnel's host.
func (fx *fixture) standIn(t *testing.T) tunnel {
	t.Helper()
	for _, directory := range []string{"bin", "tmp"} {
		must(t, os.MkdirAll(filepath.Join(fx.root, directory), 0700))
	}
	source, err := os.Open(os.Args[0])
	must(t, err)
	defer source.Close()
	path := filepath.Join(fx.root, "bin", standInName)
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
	return tunnel{host: wire.ComputerTunnelHost{Root: filepath.Join(fx.state, "tunnel"), Home: fx.home, Temp: filepath.Join(fx.root, "tmp")},
		executable: wire.ComputerTunnelExecutable{Path: path, Sha256: hex.EncodeToString(sum.Sum(nil))}}
}

// job runs one of the tunnel's longer calls to its end, saying yes each time
// the engine asks for it.
func (e *engine) job(method, operation string, body any) wire.ComputerTunnelDone {
	e.t.Helper()
	job := data[wire.ComputerTunnelJob](e.t, "ComputerTunnelJob", e.ok(method, body, operation)).Job
	next := true
	for deadline := time.Now().Add(answerBound); time.Now().Before(deadline); {
		seen := e.observe(wire.ComputerTunnelObserve{Next: &next})
		if seen.Admit != nil && *seen.Admit == job {
			e.ok("computer.tunnel.admit", wire.ComputerTunnelJob{Job: job}, operation+"-admit")
		}
		if seen.Done != nil && seen.Done.Job == job {
			return *seen.Done
		}
	}
	e.t.Fatalf("%s: the job's end is unknown", method)
	return wire.ComputerTunnelDone{}
}

func (e *engine) observe(query wire.ComputerTunnelObserve) wire.ComputerTunnelObservation {
	e.t.Helper()
	return data[wire.ComputerTunnelObservation](e.t, "ComputerTunnelObservation", e.ok("computer.tunnel.observe", query, ""))
}

// key is the connector key the owner saves, which only the engine holds.
var key = strings.Repeat("k", 32)

// serveTunnel saves the key, configures and starts the stand-in as the desktop's Connect does,
// and answers where the client listens.
func (e *engine) serveTunnel(client tunnel, computerGeneration string) string {
	e.t.Helper()
	secret := key
	saved := data[wire.ComputerCustodyAnswer](e.t, "ComputerCustodyAnswer",
		e.ok("computer.custody.configure", wire.ComputerCustodyConfigure{TunnelId: "tunnel_journey", Key: &secret, Reserved: true}, "save-key"))
	if saved.Status != "done" {
		e.t.Fatalf("save the key: %s %s", saved.Status, value(saved.Code))
	}
	configured := e.job("computer.tunnel.configure", "tunnel-configure", wire.ComputerTunnelConfigure{Host: client.host, Executable: client.executable,
		TunnelId: "tunnel_journey",
		Electron: filepath.Join(e.fx.root, "electron"), Entry: filepath.Join(e.fx.root, "entry.js"), LaunchContract: filepath.Join(e.fx.root, "launch.json")})
	if configured.Status != "ok" {
		e.t.Fatalf("configure: %s %s", configured.Status, value(configured.Code))
	}
	started := e.job("computer.tunnel.start", "tunnel-start", wire.ComputerTunnelStart{Host: client.host, Executable: client.executable,
		ConnectorGeneration: "1", ComputerGeneration: computerGeneration, BuildId: buildID, LaunchContractSha256: buildID, Stops: "0"})
	if started.Status != "ok" || value(started.Outcome) != "ready" {
		e.t.Fatalf("start: %s %s %s", started.Status, value(started.Outcome), value(started.Code))
	}
	return value(started.HealthBaseUrl)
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
