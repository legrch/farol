//go:build darwin || linux

// Package probe runs one chosen Codex executable for its version and for the
// schema it generates, and says what they prove. It runs nothing else, uses no
// shell, opens no connection and gives the program an empty home, so that no
// profile of the owner is read or changed.
package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const (
	versionTime = 5 * time.Second
	schemaTime  = 15 * time.Second
	outputBytes = 256 << 10
	endGrace    = time.Second
	// A folder of a killed engine goes once no probe could still use it.
	abandoned = 24 * time.Hour
	prefix    = "probe-"
	// safePath follows the folder of the executable: its npm entry looks for node.
	safePath = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
)

// Client probes in private folders below one scratch root, and removes each.
type Client struct {
	root            string
	version, schema limits
	now             func() time.Time
}

var (
	_ client.CodexProbe = (*Client)(nil)
	_ client.CodexPick  = (*Client)(nil)
)

// New is inert. The scratch root is created by the first probe.
func New(scratchRoot string) *Client {
	return &Client{root: scratchRoot, version: limits{versionTime, outputBytes, endGrace},
		schema: limits{schemaTime, outputBytes, endGrace}, now: time.Now}
}

// NewCheck is the probe of a check of a Codex. It works below the folder of the
// state directory that the desktop's own check used, so that what that one left
// is swept too.
func NewCheck(stateDirectory string) *Client {
	return New(filepath.Join(stateDirectory, "codex-host-probe"))
}

// NewRoute is the probe of the approval of a route, which works in folders of
// its own below the state directory.
func NewRoute(stateDirectory string) *Client {
	return New(filepath.Join(stateDirectory, "codex-route"))
}

// Probe reads the executable in full before and after it ran. What it answers is
// about those bytes alone, and only the saved ones are run.
func (c *Client) Probe(ctx context.Context, selected codex.Selected) (codex.Probed, error) {
	before, err := read(ctx, selected.Path)
	if err != nil {
		return codex.Probed{}, err
	}
	if before.path != selected.Path || before.sha256 != selected.SHA256 {
		return codex.Probed{}, refuse(codex.HostRecheck)
	}
	return c.examine(ctx, selected.Path, before, codex.HostRecheck)
}

// read is the first reading of what a name leads to.
func read(ctx context.Context, name string) (pinned, error) {
	before, err := pin(ctx, name)
	if ctx.Err() != nil {
		return pinned{}, refuse(codex.ProbeFailed)
	}
	return before, err
}

// examine runs what was read under name. replaced is the code where another file
// stands there before the second run, which then does not start.
func (c *Client) examine(ctx context.Context, name string, before pinned, replaced string) (codex.Probed, error) {
	work, err := c.folder()
	if err != nil {
		return codex.Probed{}, refuse(codex.ProbeFailed)
	}
	defer os.RemoveAll(work)
	home, schema := filepath.Join(work, "home"), filepath.Join(work, "schema")
	if os.Mkdir(home, 0o700) != nil {
		return codex.Probed{}, refuse(codex.ProbeFailed)
	}
	environment := []string{"HOME=" + home, "PATH=" + filepath.Dir(before.path) + ":" + safePath, "NO_COLOR=1", "TERM=dumb"}
	said, err := run(ctx, work, environment, c.version, before.path, "--version")
	if err != nil {
		return codex.Probed{}, refuse(codex.ProbeFailed)
	}
	// A replacement between this look and the start of the process cannot be
	// excluded on macOS. The measurement afterwards finds it.
	if !before.stands() {
		return codex.Probed{}, refuse(replaced)
	}
	if _, err := run(ctx, work, environment, c.schema, before.path, "app-server", "generate-json-schema", "--experimental", "--out", schema); err != nil {
		return codex.Probed{}, refuse(codex.ProbeFailed)
	}
	output, files := string(said), within(schema)
	base, err := files.inspect(schema, output)
	if err != nil {
		return codex.Probed{}, incompatible(err, output)
	}
	found := codex.Probed{Path: before.path, SHA256: before.sha256, Version: versionOf(output), Protocol: codex.Protocol, SchemaSHA256: base,
		Handoff: witness(files.handoff(output)), Followup: witness(files.control(output, followup)),
		Message: witness(files.control(output, message)), Interrupt: witness(files.control(output, interrupt)),
		Unattended: witness(files.control(output, unattended))}
	// The schema does not say what Codex does with the turn that an interrupt names.
	if found.Interrupt.Supported() && !codex.Interrupts(found.Version) {
		found.Interrupt = codex.Witness{Code: codex.InterruptLacking}
	}
	// One generated schema is read by every proof, and one file ran. Either that
	// is another now proves nothing.
	again, err := files.inspect(schema, output)
	after, unpinned := pin(ctx, name)
	if err != nil || unpinned != nil || again != base || after != before ||
		found.Handoff.Supported() && (found.Handoff.BaseSchemaSHA256 != base || witness(files.handoff(output)) != found.Handoff) {
		found.Handoff = codex.Witness{Code: codex.TaskSourceChanged}
	}
	if ctx.Err() != nil {
		return codex.Probed{}, refuse(codex.ProbeFailed)
	}
	return found.Joined(), nil
}

func (read source) inspect(root, output string) (string, error) {
	if !owned(root) {
		return "", refuse(codex.SchemaUnsafe)
	}
	base, _, err := read.base(output)
	return base, err
}

// incompatible names the baseline check that refused and the version it refused.
func incompatible(err error, output string) error {
	detail := codex.Incompatible
	var failed *domain.CodexFailure
	if errors.As(err, &failed) {
		detail = failed.Code
	}
	return &domain.CodexFailure{Code: codex.Incompatible, Detail: detail, Version: versionOf(output)}
}

// folder is a new private one, by its canonical path.
func (c *Client) folder() (string, error) {
	if !filepath.IsAbs(c.root) || strings.ContainsRune(c.root, 0) {
		return "", errRun
	}
	if err := os.MkdirAll(c.root, 0o700); err != nil {
		return "", err
	}
	if !owned(c.root) {
		return "", errRun
	}
	if err := os.Chmod(c.root, 0o700); err != nil {
		return "", err
	}
	c.sweep()
	root, err := filepath.EvalSymlinks(c.root)
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(root, prefix)
}

func (c *Client) sweep() {
	names, _ := os.ReadDir(c.root)
	for _, name := range names {
		info, err := name.Info()
		if err == nil && info.IsDir() && strings.HasPrefix(name.Name(), prefix) && c.now().Sub(info.ModTime()) > abandoned {
			_ = os.RemoveAll(filepath.Join(c.root, name.Name()))
		}
	}
}
