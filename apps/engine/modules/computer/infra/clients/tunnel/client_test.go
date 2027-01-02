//go:build unix

package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/argument"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
	"github.com/legrch/farol/tests/support/tunnelfixture"
)

// anchorMode turns this test binary into the anchor process. lateAnchorMode is
// an anchor that hears of the loss of its owner only once the file "release"
// exists, and ownerMode is a backend that owns one tunnel until it is killed.
const (
	anchorMode     = "tunnel-anchor-test"
	lateAnchorMode = "tunnel-late-anchor-test"
	ownerMode      = "tunnel-owner-test"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == ownerMode {
		os.Exit(own(os.Args[2], os.Args[3]))
	}
	if len(os.Args) > 1 && os.Args[1] == lateAnchorMode {
		read, write, err := os.Pipe()
		if err != nil {
			os.Exit(1)
		}
		owner := os.Stdin
		os.Stdin = read
		go func() {
			_, _ = io.Copy(io.Discard, owner)
			for exists("mode") && !exists("release") {
				time.Sleep(5 * time.Millisecond)
			}
			_ = write.Close()
		}()
		os.Exit(Anchor(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == anchorMode {
		// A test makes the anchor lose itself, so that it never signals one.
		go func() {
			for range time.Tick(10 * time.Millisecond) {
				if _, err := os.Stat("lose-anchor"); err == nil {
					os.Exit(1)
				}
			}
		}()
		os.Exit(Anchor(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// own starts the tunnel of the root, says so and waits for its end: the kill of
// the test, or the close of its input should the test be gone.
func own(root, executable string) int {
	content, err := os.ReadFile(executable)
	self, selfErr := os.Executable()
	if err != nil || selfErr != nil {
		return 1
	}
	sum := sha256.Sum256(content)
	supervisor, err := New(Config{
		Root:   root,
		Home:   filepath.Dir(root),
		Temp:   filepath.Dir(root),
		Anchor: []string{self, lateAnchorMode},
	})
	if err != nil {
		return 1
	}
	started, err := supervisor.Start(context.Background(), startOf(executable, hex.EncodeToString(sum[:])))
	if err != nil || started.Outcome != clientport.TunnelReady {
		return 1
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

func startOf(path, digest string) clientport.TunnelStart {
	return clientport.TunnelStart{
		Executable: tunnel.Executable{
			Path:   path,
			SHA256: digest,
		},
		ConnectorGeneration:  1,
		ComputerGeneration:   2,
		BuildID:              strings.Repeat("b", 64),
		LaunchContractSHA256: strings.Repeat("c", 64),
	}
}

type harness struct {
	// changed makes a test's Recheck refuse.
	changed    atomic.Bool
	t          *testing.T
	supervisor *Client
	root       string
	start      clientport.TunnelStart
	// status is what the endpoint answers on /readyz.
	status atomic.Int32
	// probed counts readiness requests.
	probed atomic.Int32
	// report is what the endpoint answers on /health?details=true; empty is 503.
	report atomic.Value
	// metrics is what the endpoint answers on /metrics; empty is 503.
	metrics atomic.Value

	mutex  sync.Mutex
	groups []int
	runs   []*run
}

// newHarness builds a supervisor over real processes with shortened limits. Its
// cleanup stops the tunnel and fails the test if any process of it remains.
func newHarness(t *testing.T, mode string) *harness {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	root := filepath.Join(base, "connector")
	must(t, os.Mkdir(root, 0o700))
	executable := filepath.Join(base, "tunnel-client")
	must(t, os.WriteFile(executable, []byte(tunnelfixture.Client), 0o700))
	self, err := os.Executable()
	must(t, err)

	h := &harness{
		t:    t,
		root: root,
	}
	h.status.Store(http.StatusOK)
	h.report.Store("")
	h.metrics.Store("")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch body := h.report.Load().(string); {
		case r.URL.Path == "/readyz":
			h.probed.Add(1)
			w.WriteHeader(int(h.status.Load()))
		case r.URL.Path == "/metrics" && h.metrics.Load().(string) != "":
			_, _ = io.WriteString(w, h.metrics.Load().(string))
		case r.URL.String() != "/health?details=true":
			w.WriteHeader(http.StatusNotFound)
		case body == "":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = io.WriteString(w, body)
		}
	}))
	t.Cleanup(server.Close)
	h.write("endpoint", server.URL+"\n")
	h.write("mode", mode)

	h.supervisor, err = New(Config{
		Root:   root,
		Home:   base,
		Temp:   base,
		Anchor: []string{self, anchorMode},
	})
	must(t, err)
	h.supervisor.limits = limits{
		grace:     100 * time.Millisecond,
		kill:      5 * time.Second,
		startup:   100 * time.Millisecond,
		poll:      10 * time.Millisecond,
		probe:     5 * time.Millisecond,
		configure: time.Minute,
		doctor:    time.Minute,
		register:  30 * time.Second,
		held:      30 * time.Second,
	}
	real := h.supervisor.system.spawn
	h.supervisor.system.spawn = func(anchor []string, run process.Command) (*process.Process, error) {
		started, err := real(anchor, run)
		if started != nil {
			h.mutex.Lock()
			h.groups = append(h.groups, started.Group)
			h.mutex.Unlock()
		}
		return started, err
	}
	h.start = startOf(executable, digestOf(t, executable))
	t.Cleanup(h.clean)
	return h
}

// clean stops what the supervisor still owns and signals nothing itself: a
// remembered number may be another process's by now. A leftover fails the test.
func (h *harness) clean() {
	_ = h.supervisor.Shutdown()
	h.mutex.Lock()
	defer h.mutex.Unlock()
	for _, group := range h.groups {
		if !eventually(func() bool { return gone(-group) }) {
			h.t.Errorf("group %d of the test remains", group)
		}
	}
	for _, name := range []string{"client.pid", "grandchild.pid"} {
		if pid, ok := h.pid(name); ok && !eventually(func() bool { return gone(pid) }) {
			h.t.Errorf("%s %d remains", name, pid)
		}
	}
	for _, r := range h.runs {
		select {
		case <-r.watched:
		case <-time.After(10 * time.Second):
			h.t.Error("a watcher of the test remains")
		}
	}
}

func (h *harness) write(name, content string) {
	h.t.Helper()
	must(h.t, os.WriteFile(filepath.Join(h.root, name), []byte(content), 0o600))
}

func (h *harness) read(name string) string {
	h.t.Helper()
	content, err := os.ReadFile(filepath.Join(h.root, name))
	must(h.t, err)
	return string(content)
}

func (h *harness) pid(name string) (int, bool) {
	content, err := os.ReadFile(filepath.Join(h.root, name))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
	return pid, err == nil && pid > 1
}

// group is the last started group.
func (h *harness) group() int {
	h.t.Helper()
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if len(h.groups) == 0 {
		h.t.Fatal("nothing was spawned")
	}
	return h.groups[len(h.groups)-1]
}

func (h *harness) spawned() int {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return len(h.groups)
}

func (h *harness) run() (*clientport.TunnelStarted, error) {
	result, err := h.supervisor.Start(context.Background(), h.start)
	h.supervisor.mutex.Lock()
	current := h.supervisor.current
	h.supervisor.mutex.Unlock()
	if current != nil {
		h.mutex.Lock()
		h.runs = append(h.runs, current)
		h.mutex.Unlock()
	}
	return result, err
}

func (h *harness) ready() {
	h.t.Helper()
	result, err := h.run()
	must(h.t, err)
	if result.Outcome != clientport.TunnelReady {
		h.t.Fatalf("start: %+v", result)
	}
}

// gone says that neither a process nor, for a negative id, a group exists.
func gone(id int) bool { return errors.Is(syscall.Kill(id, 0), syscall.ESRCH) }

func TestNewAdmitsOnlyAbsolutePathsAndBoundedReadiness(t *testing.T) {
	valid := Config{
		Root:   "/r",
		Home:   "/h",
		Temp:   "/t",
		Anchor: []string{"/a", "anchor"},
	}
	s, err := New(valid)
	must(t, err)
	if s.config.Readiness != 10*time.Second || s.limits.grace != 500*time.Millisecond || s.limits.kill != time.Second ||
		s.limits.startup != time.Second || s.limits.poll != 50*time.Millisecond || s.limits.register != time.Second {
		t.Fatalf("defaults: %+v %+v", s.config, s.limits)
	}
	for name, change := range map[string]func(*Config){
		"root":            func(c *Config) { c.Root = "r" },
		"home":            func(c *Config) { c.Home = "" },
		"temp":            func(c *Config) { c.Temp = "/t\x00" },
		"no anchor":       func(c *Config) { c.Anchor = nil },
		"relative anchor": func(c *Config) { c.Anchor = []string{"anchor"} },
		"short readiness": func(c *Config) { c.Readiness = 99 * time.Millisecond },
		"long readiness":  func(c *Config) { c.Readiness = 30*time.Second + time.Millisecond },
	} {
		config := valid
		change(&config)
		if _, err := New(config); !errors.Is(err, errOptions) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNonceIsFresh(t *testing.T) {
	first, err := nonce()
	must(t, err)
	second, err := nonce()
	must(t, err)
	if first == second || len(first) != 32 {
		t.Fatalf("nonce %q %q", first, second)
	}
}

var (
	must       = tunnelfixture.Must
	digestOf   = tunnelfixture.Digest
	eventually = tunnelfixture.Eventually
	golden     = tunnelfixture.Golden
)

func TestRunCommandMatchesTypeScript(t *testing.T) {
	var rows struct {
		Run []struct {
			Root           string
			ExecutablePath string
			HomePath       string
			TempPath       string
			Arguments      []string
			Environment    map[string]string
		}
	}
	golden(t, "tunnel-command.json", &rows)
	if len(rows.Run) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows.Run {
		s := &Client{config: Config{
			Root: row.Root,
			Home: row.HomePath,
			Temp: row.TempPath,
		}}
		built := s.command(row.ExecutablePath, argument.RunArguments(place.ProfileRoot(row.Root), place.HealthURLFile(row.Root), place.PidFile(row.Root)), 0)
		if !slices.Equal(built.Arguments, row.Arguments) {
			t.Errorf("%s: arguments %q", row.Root, built.Arguments)
		}
		environment := map[string]string{}
		for _, entry := range built.Environment {
			name, value, _ := strings.Cut(entry, "=")
			environment[name] = value
		}
		if len(environment) != len(built.Environment) || len(environment) != len(row.Environment) {
			t.Errorf("%s: environment %q", row.Root, built.Environment)
		}
		for name, value := range row.Environment {
			if environment[name] != value {
				t.Errorf("%s: %s=%q, want %q", row.Root, name, environment[name], value)
			}
		}
	}
}
