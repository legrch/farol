//go:build darwin || linux

package engine

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// ended runs one command and reads both of its streams to their ends.
func ended(t *testing.T, c *connector, operation, line string) (result wire.ComputerConnectorProcessResult, stdout, stderr string) {
	t.Helper()
	return followed(t, c, operation, c.ok("computer.process.start", wire.ComputerConnectorProcessStart{
		Execution:   c.opened.Execution,
		CallId:      c.callID(),
		WorkspaceId: new(c.folder),
		RelativeCwd: ".",
		Command:     line,
		Write:       new(false),
	}, operation))
}

// followed reads a command that start answered for to the ends of its streams.
func followed(t *testing.T, c *connector, operation string, start wire.Outcome) (result wire.ComputerConnectorProcessResult, stdout, stderr string) {
	t.Helper()
	var command wire.ComputerConnectorProcessStarted
	must(t, json.Unmarshal(start.Data, &command))
	var out, errs strings.Builder
	offsets := [2]string{"0", "0"}
	for deadline := time.Now().Add(answerBound); time.Now().Before(deadline); {
		outcome := c.ok("computer.process.read", wire.ComputerConnectorProcessRead{
			Execution:    c.opened.Execution,
			CallId:       c.callID(),
			OperationId:  operation,
			Handle:       command.Handle,
			StdoutOffset: offsets[0],
			StderrOffset: offsets[1],
		}, "")
		result = wire.ComputerConnectorProcessResult{}
		must(t, json.Unmarshal(outcome.Data, &result))
		for i, part := range []struct {
			into *strings.Builder
			from string
		}{{&out, result.StdoutBase64}, {&errs, result.StderrBase64}} {
			raw, err := base64.StdEncoding.DecodeString(part.from)
			must(t, err)
			part.into.Write(raw)
			offsets[i] = []string{result.StdoutNext, result.StderrNext}[i]
		}
		if result.State != "running" && offsets[0] == result.StdoutBytes && offsets[1] == result.StderrBytes {
			return result, out.String(), errs.String()
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s did not end: %+v", operation, result)
	return
}

// The answer about a command says how it ended, holds both streams byte for
// byte, and says when Farol stopped it at the 4 MiB the two streams share.
func TestACommandsAnswerSaysHowItEnded(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the fence of this test is the Linux one")
	}
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	allowCommands(e)
	c := e.connect()
	c.discover()
	const limit = 4 << 20
	for i, row := range []struct {
		line   string
		code   int // -1: none
		signal uint32
		stdout string
		stderr string
	}{
		{"echo out; echo err >&2; exit 3", 3, 0, "out\n", "err\n"},
		{"echo before; kill -TERM $$", -1, 15, "before\n", ""},
		{`printf 'a\360\237\214'`, 0, 0, "a\xf0\x9f\x8c", ""},
		{`printf 'a\000b'`, 0, 0, "a\x00b", ""},
		{"echo x > made", 1, 0, "", "made: Permission denied"}, // not allowed to write
	} {
		result, stdout, stderr := ended(t, c, fmt.Sprint("ends-", i), row.line)
		code := -1
		if result.ExitCode != nil {
			code = int(*result.ExitCode)
		}
		if code != row.code || result.ExitSignal != row.signal || stdout != row.stdout || !strings.Contains(stderr, row.stderr) || result.OutputLimitReached {
			t.Errorf("%q: code %d, signal %d, stdout %q, stderr %q", row.line, code, result.ExitSignal, stdout, stderr)
		}
	}
	result, stdout, stderr := ended(t, c, "full", "head -c 4194304 /dev/zero")
	if result.OutputLimitReached || len(stdout) != limit || stderr != "" {
		t.Errorf("exactly at the limit: %d and %d bytes, stopped %v", len(stdout), len(stderr), result.OutputLimitReached)
	}
	result, stdout, stderr = ended(t, c, "over", "head -c 3000000 /dev/zero; head -c 3000000 /dev/zero >&2; sleep 30")
	total := func(v string) int {
		n, err := strconv.Atoi(v)
		must(t, err)
		return n
	}
	if !result.OutputLimitReached || result.ExitCode != nil || len(stdout)+len(stderr) != limit || total(result.StdoutBytes)+total(result.StderrBytes) != limit {
		t.Errorf("over the limit: %d and %d bytes, stopped %v, code %v", len(stdout), len(stderr), result.OutputLimitReached, result.ExitCode)
	}
}

// A remove takes one ordinary file, of the version that was read.
func TestARemoveTakesTheOneFileItNames(t *testing.T) {
	t.Parallel()
	fx, _, c, _ := writing(t)
	plain := fx.write(t, "workspace/plain", "x\n")
	bin := fx.write(t, "workspace/bin", "a\x00\xff")
	moved := fx.write(t, "workspace/moved", "v2\n")
	target := fx.write(t, "workspace/target", "x\n")
	hook := fx.write(t, "workspace/.git/config", "x\n")
	must(t, os.Symlink(target, filepath.Join(fx.workspace, "link")))
	two := fx.write(t, "workspace/two", "x\n")
	must(t, os.Link(two, filepath.Join(fx.workspace, "other")))
	must(t, os.Mkdir(filepath.Join(fx.workspace, "folder"), 0700))
	for i, row := range []struct {
		path string
		read string
		code string
		on   string
		left bool
	}{
		{"plain", "x\n", "", plain, false},
		{"plain", "x\n", "WORKSPACE_NOT_FOUND", plain, false},
		{"bin", "a\x00\xff", "", bin, false},
		{"moved", "v1\n", "WORKSPACE_MUTATION_CONFLICT", moved, true},
		{"folder", "", "WORKSPACE_NOT_A_FILE", filepath.Join(fx.workspace, "folder"), true},
		{"link", "x\n", "WORKSPACE_PATH_REFUSED", target, true},
		{"two", "x\n", "WORKSPACE_PATH_REFUSED", two, true},
		{".git/config", "x\n", "WORKSPACE_PATH_REFUSED", hook, true},
	} {
		response := data[wire.ComputerConnectorMutationResponse](t, "ComputerConnectorMutationResponse", c.ok("computer.workspace.remove",
			wire.ComputerConnectorRemove{
				Execution:      c.opened.Execution,
				CallId:         c.callID(),
				WorkspaceId:    c.folder,
				RelativePath:   row.path,
				ExpectedSHA256: digest(row.read),
			},
			fmt.Sprint("remove-", i)))
		code := failedWith(t, response)
		_, err := os.Lstat(row.on)
		if code != row.code || (err == nil) != row.left {
			t.Errorf("%s: %q, left %v, want %q and %v", row.path, code, err == nil, row.code, row.left)
		}
	}
}
