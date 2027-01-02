// Package lease_test holds the Go lease against the TypeScript one, run by Node
// from its source, over one file.
package lease_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/pkg/lease"
)

// generation has the characters the two JSON encoders could spell differently.
const generation = `<build>&"1"\` + "\u00e9\U0001f600"

var roles = []string{"admission", "promotion"}

// node finds a Node that runs TypeScript source, or says why this test cannot
// run.
func node(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the TypeScript lease is Darwin only")
	}
	found, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH to run apps/desktop/host/startup/lease.ts")
	}
	version, err := exec.Command(found, "-p", "process.versions.node").Output()
	major, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
	if number, parsed := strconv.Atoi(major); err != nil || parsed != nil || number < 24 {
		t.Skipf("apps/desktop/host/startup/lease.ts needs Node 24, found %q: %v", version, err)
	}
	return found
}

// peer is a running process that answers each line it is sent.
type peer struct {
	t       *testing.T
	command *exec.Cmd
	input   io.WriteCloser
	output  *bufio.Reader
	errors  strings.Builder
}

// start runs a child that ends when the test does, or after a minute when it
// hangs, which fails the read that waits for it.
func start(t *testing.T, environment []string, name string, arguments ...string) *peer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	p := &peer{
		t:       t,
		command: exec.CommandContext(ctx, name, arguments...),
	}
	p.command.Env, p.command.Stderr = append(os.Environ(), environment...), &p.errors
	input, err := p.command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := p.command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.input, p.output = input, bufio.NewReader(output)
	if err := p.command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.input.Close()
		p.command.Wait()
		cancel()
	})
	return p
}

func (p *peer) answer() string {
	p.t.Helper()
	line, err := p.output.ReadString('\n')
	if err != nil {
		p.command.Wait()
		p.t.Fatalf("no answer: %v\n%s", err, p.errors.String())
	}
	return strings.TrimSuffix(line, "\n")
}

func (p *peer) ask(command, want string) {
	p.t.Helper()
	if _, err := fmt.Fprintln(p.input, command); err != nil {
		p.t.Fatal(err)
	}
	if got := p.answer(); got != want {
		p.t.Fatalf("%s: %q, want %q\n%s", command, got, want, p.errors.String())
	}
}

// kill ends the process without letting it release anything. Once Wait has
// returned the kernel has closed its descriptors.
func (p *peer) kill() {
	p.t.Helper()
	if err := p.command.Process.Kill(); err != nil {
		p.t.Fatal(err)
	}
	if err := p.command.Wait(); err == nil {
		p.t.Fatal("the holder ended by itself")
	}
}

// profile is one profile directory as each side names it: TypeScript takes the
// user data directory, Go the state directory in it.
func profile(t *testing.T) (userData, state, file string) {
	// The TypeScript side compares no path, but both must reach one file.
	userData = t.TempDir()
	state = filepath.Join(userData, "farol-state")
	return userData, state, filepath.Join(state, "promotion.lease")
}

// typescript starts the TypeScript side. Go's test cache does not see what the
// Node child reads, so the two sources it runs are read here as well: a change
// to either then runs these tests again.
func typescript(t *testing.T, executable, userData string) *peer {
	t.Helper()
	for _, source := range []string{"peer.mjs", "../../../apps/desktop/host/startup/lease.ts"} {
		if _, err := os.ReadFile(source); err != nil {
			t.Fatal(err)
		}
	}
	return start(t, nil, executable, "peer.mjs", userData, generation)
}

func golang(t *testing.T, state, role string) *lease.Lease {
	t.Helper()
	l, err := lease.New(state, generation, role)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func taken(t *testing.T, l *lease.Lease) *lease.Held {
	t.Helper()
	held, busy, err := l.Acquire(context.Background())
	if held == nil || busy || err != nil {
		t.Fatal("not taken", busy, err)
	}
	t.Cleanup(func() { held.Release() })
	return held
}

func busy(t *testing.T, l *lease.Lease) {
	t.Helper()
	held, busy, err := l.Acquire(context.Background())
	if held != nil || !busy || err != nil {
		t.Fatal("not busy", held, busy, err)
	}
}

// record is the file's text with what differs from one holder to the next
// taken out.
func record(t *testing.T, file string) string {
	t.Helper()
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, varying := range []struct {
		pattern     string
		replacement string
	}{
		{`"pid":[1-9][0-9]*,`, `"pid":0,`},
		{`"nonce":"[0-9a-f]{32}"`, `"nonce":""`},
		{`"acquiredAt":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z"`, `"acquiredAt":""`},
	} {
		compiled := regexp.MustCompile(varying.pattern)
		if !compiled.Match(text) {
			t.Fatalf("no %s in %q", varying.pattern, text)
		}
		text = compiled.ReplaceAll(text, []byte(varying.replacement))
	}
	return string(text)
}

func TestTypeScriptAndGoExcludeEachOther(t *testing.T) {
	executable := node(t)
	for _, typed := range roles {
		for _, role := range roles {
			t.Run(typed+" and "+role, func(t *testing.T) {
				userData, state, file := profile(t)
				other := typescript(t, executable, userData)

				other.ask("acquire "+typed, "held")
				theirs := record(t, file)
				busy(t, golang(t, state, role))
				other.ask("verify", "true")
				other.ask("release", "released")

				held := taken(t, golang(t, state, role))
				ours := record(t, file)
				other.ask("acquire "+typed, "busy")
				if err := held.Verify(); err != nil {
					t.Fatal(err)
				}
				if err := held.Release(); err != nil {
					t.Fatal(err)
				}
				other.ask("acquire "+typed, "held")

				// One role written by each side is the same bytes.
				if strings.Replace(ours, `"role":"`+role+`"`, `"role":"`+typed+`"`, 1) != theirs {
					t.Fatalf("Go %q\nTypeScript %q", ours, theirs)
				}
			})
		}
	}
}

func TestTheTypeScriptProbeSeesAGoHold(t *testing.T) {
	executable := node(t)
	userData, state, _ := profile(t)
	other := typescript(t, executable, userData)
	other.ask("probe", "false")
	for _, role := range roles {
		held := taken(t, golang(t, state, role))
		other.ask("probe", "true")
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		other.ask("probe", "false")
	}
}

func TestAKilledTypeScriptHolderFreesTheLock(t *testing.T) {
	executable := node(t)
	for _, role := range roles {
		userData, state, _ := profile(t)
		holder := typescript(t, executable, userData)
		holder.ask("acquire "+role, "held")
		busy(t, golang(t, state, role))
		holder.kill()
		taken(t, golang(t, state, role))
	}
}

const holdState = "FAROL_TEST_HOLD_STATE"

// TestHoldUntilKilled is the Go holder of the next test. It does nothing on its
// own.
func TestHoldUntilKilled(t *testing.T) {
	state := os.Getenv(holdState)
	if state == "" {
		return
	}
	taken(t, golang(t, state, "admission"))
	fmt.Println("held")
	io.Copy(io.Discard, os.Stdin)
}

func TestAKilledGoHolderFreesTheLock(t *testing.T) {
	executable := node(t)
	userData, state, _ := profile(t)
	holder := start(t, []string{holdState + "=" + state}, os.Args[0], "-test.run=^TestHoldUntilKilled$")
	if got := holder.answer(); got != "held" {
		t.Fatal(got)
	}
	other := typescript(t, executable, userData)
	other.ask("acquire promotion", "busy")
	holder.kill()
	other.ask("acquire promotion", "held")
}

// A removed or replaced file is the one way to two holders. Each holder's check
// then refuses the one whose file lost the name.
func TestASwappedFileIsSeenByTheOldHolder(t *testing.T) {
	executable := node(t)
	swap := func(t *testing.T, file string) {
		t.Helper()
		if err := os.WriteFile(file+".next", nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file+".next", file); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("under TypeScript", func(t *testing.T) {
		userData, state, file := profile(t)
		other := typescript(t, executable, userData)
		other.ask("acquire admission", "held")
		swap(t, file)
		other.ask("verify", "false")
		held := taken(t, golang(t, state, "promotion"))
		if err := held.Verify(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("under Go", func(t *testing.T) {
		userData, state, file := profile(t)
		held := taken(t, golang(t, state, "admission"))
		swap(t, file)
		if err := held.Verify(); err == nil {
			t.Fatal("the old holder still passes")
		}
		other := typescript(t, executable, userData)
		other.ask("acquire promotion", "held")
		other.ask("verify", "true")
	})
}
