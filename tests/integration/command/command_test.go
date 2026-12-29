package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
)

// These tests pin the one-shot command dispatch of boot.Run: which first tokens are
// recognised, and the exit code, stdout bytes and diagnostics bytes of every
// command and of serve on inputs that are refused before any filesystem,
// descriptor or network effect. They are characterization of today's behavior;
// a later change of the dispatch mechanism must keep every row byte-identical.

const (
	desktopLauncherCommand = "run-desktop-launcher"
)

const applicationUsage = "usage: farol serve --state-directory <path> --owner <id> --home <path>, serve --profile <id>, or run --state-directory <path> [--home <path>]\n"

// applicationCommands lists every one-shot command in dispatch order.
var applicationCommands = []string{
	desktopLauncherCommand,
	"discover-preserved-profile",
	"observe-preserved-profile",
	"prepare-preserved-recovery",
	"prepare-empty-recovery",
	"inspect-empty-recovery",
	"inspect-prepared-empty-recovery",
	"prepare-installed-empty-recovery",
	"inspect-native-state",
	"inspect-terminated-profile",
	"record-native-terminal",
	"export-support",
	"computer-mcp",
	"run",
}

// applicationUntouched fails the test run if a stream is used at all.
type applicationUntouched struct{}

func (applicationUntouched) Read([]byte) (int, error)  { panic("unexpected stdin read") }
func (applicationUntouched) Write([]byte) (int, error) { panic("unexpected stdout write") }
func (applicationUntouched) Close() error              { panic("unexpected stream close") }

// applicationInput is a deadline-capable stdin that is empty or fails to read.
type applicationInput struct {
	err       error
	closes    int
	deadlines int
}

func (s *applicationInput) Read([]byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	return 0, io.EOF
}
func (s *applicationInput) Close() error                    { s.closes++; return nil }
func (s *applicationInput) SetReadDeadline(time.Time) error { s.deadlines++; return nil }

// applicationOutput records stdout and whether the command closed it.
type applicationOutput struct {
	bytes.Buffer
	closes int
}

func (s *applicationOutput) Close() error                   { s.closes++; return nil }
func (*applicationOutput) SetWriteDeadline(time.Time) error { return nil }

func applicationBinding(root string) []string {
	return []string{"--profile", "p1", "--profile-root", root, "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
}

const (
	applicationDevRoot       = "/nonexistent/Farol Dev/farol-state/go-core"
	applicationInstalledRoot = "/nonexistent/io.github.legrch.farol/farol-state/go-core"
)

func applicationTerminalFlags() []string {
	return []string{"--profile", "p1", "--profile-root", applicationDevRoot, "--profile-device", "1", "--profile-inode", "2"}
}

func applicationJoin(parts ...[]string) []string {
	var all []string
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

type applicationCase struct {
	name        string
	args        []string
	stdin       string // "" untouched streams, "empty" EOF, "closed" read error
	code        int
	stdout      string
	diagnostics string
}

func applicationCases() []applicationCase {
	var cases []applicationCase
	refuse := func(command string, bare, extra, unknownFlag *applicationCase, stdin ...applicationCase) {
		add := func(label string, c *applicationCase, args ...string) {
			if c == nil {
				return
			}
			row := *c
			row.name = command + "/" + label
			row.args = append([]string{command}, args...)
			cases = append(cases, row)
		}
		add("bare", bare)
		add("extra", extra, "unexpected")
		add("unknown-flag", unknownFlag, "--unknown")
		for _, c := range stdin {
			c.args = append([]string{command}, c.args...)
			c.name = command + "/" + c.name
			cases = append(cases, c)
		}
	}
	silent := &applicationCase{code: 2}
	silentExtra := &applicationCase{code: 2}
	stdinCases := func(args []string, diagnostics string) []applicationCase {
		return []applicationCase{
			{name: "empty-stdin", args: args, stdin: "empty", code: 2, diagnostics: diagnostics},
			{name: "closed-stdin", args: args, stdin: "closed", code: 2, diagnostics: diagnostics},
		}
	}

	refuse(desktopLauncherCommand, &applicationCase{code: 78}, &applicationCase{code: 78}, nil)
	for _, command := range []string{"discover-preserved-profile", "observe-preserved-profile", "prepare-preserved-recovery", "prepare-empty-recovery"} {
		refuse(command, silent, silentExtra, nil, stdinCases(applicationBinding(applicationDevRoot), "")...)
	}
	refuse("prepare-installed-empty-recovery", silent, silentExtra, nil, stdinCases(applicationBinding(applicationInstalledRoot), "")...)
	refuse("inspect-empty-recovery",
		&applicationCase{code: 2, diagnostics: "EMPTY_RECOVERY_INSPECTION_INPUT_INVALID\n"},
		&applicationCase{code: 2, diagnostics: "EMPTY_RECOVERY_INSPECTION_INPUT_INVALID\n"}, nil,
		stdinCases(applicationBinding(applicationDevRoot), "")...)
	refuse("inspect-prepared-empty-recovery", silent, silentExtra, nil, stdinCases(applicationBinding(applicationDevRoot), "")...)
	refuse("inspect-native-state",
		&applicationCase{code: 2, diagnostics: "NATIVE_STATE_INSPECTION_INPUT_INVALID\n"},
		&applicationCase{code: 2, diagnostics: "NATIVE_STATE_INSPECTION_INPUT_INVALID\n"}, nil)
	refuse("inspect-terminated-profile",
		&applicationCase{code: 2, diagnostics: "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n"},
		&applicationCase{code: 2, diagnostics: "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n"}, nil,
		stdinCases(applicationBinding(applicationDevRoot), "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n")...)
	refuse("record-native-terminal", silent, silentExtra,
		&applicationCase{code: 2, diagnostics: applicationUnknownFlag("record-native-terminal", "-profile string\n    \texact backend profile ID\n  -profile-device string\n    \tselected root device, canonical decimal\n  -profile-inode string\n    \tselected root inode, canonical decimal\n  -profile-root string\n    \tselected existing physical private profile root\n  -receipt-fd string\n    \tinherited confirmation descriptor, must be 3\n")},
		// Without --receipt-fd=3 the command refuses before it reads standard input.
		append(stdinCases(applicationTerminalFlags(), ""), applicationCase{name: "wrong-receipt-fd", args: append(applicationTerminalFlags(), "--receipt-fd=4"), code: 2})...)
	// serve is a table entry too, owned by apps/engine/modules/computer/inbound/cli/launch.
	refuse("serve", silent, silentExtra,
		&applicationCase{code: 2, diagnostics: applicationUnknownFlag("serve", applicationServeFlags)})
	return cases
}

// applicationUnknownFlag is the flag package's refusal of -unknown for a set.
func applicationUnknownFlag(set, flags string) string {
	return "flag provided but not defined: -unknown\nUsage of " + set + ":\n  " + flags
}

const applicationServeFlags = "-account-home value\n    \taccount home where it differs from the native home\n" +
	"  -build-environment value\n    \ttrusted desktop build channel\n" +
	"  -child-launch string\n    \texact child launch identity\n" +
	"  -codex-read-host value\n    \toptional trusted selected Codex host slot; requires codex-read-temp\n" +
	"  -codex-read-temp value\n    \texact canonical trusted temp parent for the optional Codex read selection\n" +
	"  -computer string\n    \ttrusted current Computer identity; empty takes the one the profile or the settings record, else a new one\n" +
	"  -home string\n    \texplicit independent selected HOME\n" +
	"  -host-lifetime string\n    \ttrusted initiating host lifetime\n" +
	"  -owner string\n    \ttrusted current owner identity\n" +
	"  -previous-host-drain-confirmed\n    \ttrusted exact-profile previous host drain witness; never inferred from journal\n" +
	"  -profile string\n    \texact backend profile ID of a start without a state directory\n" +
	"  -shell-support-fd int\n    \toptional inherited trusted Shell metadata descriptor; only 3 is supported\n" +
	"  -startup-mode string\n    \tnormal runtime or fresh start (default \"normal\")\n" +
	"  -state-directory value\n    \tprivate state directory, whose native profile this engine opens and makes\n"

func TestApplicationRunPinsCommandRefusals(t *testing.T) {
	for _, c := range applicationCases() {
		t.Run(c.name, func(t *testing.T) {
			var in io.ReadCloser = applicationUntouched{}
			out := &applicationOutput{}
			var stdout io.WriteCloser = applicationUntouched{}
			input := &applicationInput{}
			switch c.stdin {
			case "empty":
				in, stdout = input, out
			case "closed":
				input.err = io.ErrClosedPipe
				in, stdout = input, out
			default:
				stdout = out
			}
			var diagnostics bytes.Buffer
			code := boot.Run(c.args, in, stdout, &diagnostics)
			if code != c.code {
				t.Fatalf("exit code = %d, want %d (diagnostics %q)", code, c.code, diagnostics.String())
			}
			if out.String() != c.stdout {
				t.Fatalf("stdout = %q, want %q", out.String(), c.stdout)
			}
			if diagnostics.String() != c.diagnostics {
				t.Fatalf("diagnostics = %q, want %q", diagnostics.String(), c.diagnostics)
			}
			if out.closes != 0 || input.closes != 0 {
				t.Fatalf("the caller's streams were closed: stdin %d, stdout %d", input.closes, out.closes)
			}
		})
	}
}

func TestApplicationRunKeepsFirstTokenExact(t *testing.T) {
	// Only an exact first token selects a command or serve. Everything else,
	// including near-matches, gets the usage line and exit 2 without touching a
	// stream.
	for _, args := range [][]string{
		nil,
		{},
		{""},
		{"unknown"},
		{"unknown", desktopLauncherCommand},
		{"serve2"},
		{"serve "},
		{" serve"},
		{"SERVE"},
		{"Serve"},
		{"-serve"},
		{"--"},
		{desktopLauncherCommand + "2"},
		{desktopLauncherCommand + " "},
		{" " + desktopLauncherCommand},
		{strings.ToUpper(desktopLauncherCommand)},
		{"run-desktop"},
		{"inspect-native-state\n"},
		{"record-native-terminal2", "--profile", "p1"},
	} {
		var diagnostics bytes.Buffer
		code := boot.Run(args, applicationUntouched{}, applicationUntouched{}, &diagnostics)
		if code != 2 || diagnostics.String() != applicationUsage {
			t.Errorf("boot.Run(%q) = %d, %q; want 2, %q", args, code, diagnostics.String(), applicationUsage)
		}
	}
}

func TestApplicationRunRecognisesEveryCommand(t *testing.T) {
	// Each listed name is dispatched to its command, never to the usage
	// refusal of an unknown first token. One extra argument keeps every command
	// on its pre-effect refusal path.
	for _, name := range applicationCommands {
		var diagnostics bytes.Buffer
		boot.Run([]string{name, "unexpected"}, applicationUntouched{}, applicationUntouched{}, &diagnostics)
		if diagnostics.String() == applicationUsage {
			t.Errorf("%s fell through to the unknown-command usage", name)
		}
	}
	seen := map[string]bool{}
	for _, name := range applicationCommands {
		if seen[name] {
			t.Errorf("duplicate command name %s", name)
		}
		seen[name] = true
	}
	if len(applicationCommands) != 14 {
		t.Errorf("commands = %d, want 14", len(applicationCommands))
	}
}

func TestApplicationRunLauncherKeepsInheritedFilesUnwrapped(t *testing.T) {
	// The launcher accepts only *os.File streams and exits 78 for anything
	// else. Reaching its platform code with real files proves the dispatch hands
	// the original stream values on without wrapping them. A real pair of pipe
	// ends is refused before use (the test executable is not farol-backend, or
	// the platform has no launcher).
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close() // a second Close after the stdout check is harmless
	want := "desktop_launcher_unsupported\n"
	if runtime.GOOS == "darwin" {
		want = "desktop_launcher_location_invalid\n"
	}
	for _, args := range [][]string{{desktopLauncherCommand}, {desktopLauncherCommand, "unexpected"}} {
		var diagnostics bytes.Buffer
		if code := boot.Run(args, read, write, &diagnostics); code != 78 || diagnostics.String() != want {
			t.Errorf("boot.Run(%q) with files = %d, %q; want 78, %q", args, code, diagnostics.String(), want)
		}
	}
	// The launcher wrote nothing to stdout in either call.
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(read); err != nil || len(data) != 0 {
		t.Errorf("launcher stdout = %q, %v; want empty", data, err)
	}
	// A wrapped or non-file stream on either side is refused without output:
	// the same 78, silently, so the code alone does not tell the cases apart.
	for name, pair := range map[string]struct {
		in  io.ReadCloser
		out io.WriteCloser
	}{
		"stdin":  {applicationUntouched{}, write},
		"stdout": {read, applicationUntouched{}},
	} {
		var diagnostics bytes.Buffer
		if code := boot.Run([]string{desktopLauncherCommand}, pair.in, pair.out, &diagnostics); code != 78 || diagnostics.Len() != 0 {
			t.Errorf("non-file %s = %d, %q; want 78 and no diagnostics", name, code, diagnostics.String())
		}
	}
}

func TestApplicationRunTellsTheRecoveryPreparationsApartByNamespace(t *testing.T) {
	// With a valid binding and a deadline-capable stdin, a command reaches the
	// read deadline only when its profile root namespace admits the binding. That
	// is the one pre-effect difference between the two empty-recovery
	// preparations; the observation commands reach it for the Dev root.
	for _, c := range []struct {
		command, root string
		deadlines     int
	}{
		{"prepare-empty-recovery", applicationDevRoot, 1},
		{"prepare-empty-recovery", applicationInstalledRoot, 0},
		{"prepare-installed-empty-recovery", applicationInstalledRoot, 1},
		{"prepare-installed-empty-recovery", applicationDevRoot, 0},
		{"discover-preserved-profile", applicationDevRoot, 1},
		{"observe-preserved-profile", applicationDevRoot, 1},
		{"prepare-preserved-recovery", applicationDevRoot, 1},
		{"discover-preserved-profile", applicationInstalledRoot, 0},
		{"inspect-empty-recovery", applicationDevRoot, 0},
		{"inspect-terminated-profile", applicationDevRoot, 0},
	} {
		in, out := &applicationInput{}, &applicationOutput{}
		var diagnostics bytes.Buffer
		code := boot.Run(append([]string{c.command}, applicationBinding(c.root)...), in, out, &diagnostics)
		if code != 2 || in.deadlines != c.deadlines {
			t.Errorf("%s %s = %d, read deadlines %d; want 2, %d", c.command, c.root, code, in.deadlines, c.deadlines)
		}
	}
}

// A launch below that passes every flag check and names no real HOME is refused
// before anything is made in its state directory.
const (
	serveState = "/nonexistent/farol-serve/state"
	// A new profile takes only a Computer the settings document could name.
	serveComputer      = "00000000-0000-4000-8000-000000000001"
	serveCodexInvalid  = "CODEX_READ_LAUNCH_INVALID\n"
	serveShellInvalid  = "SHELL_LAUNCH_METADATA_INVALID\n"
	serveLaunchInvalid = "farol backend: PROFILE_BINDING_INVALID\n"
	serveStateRefused  = "farol backend: native_profile_storage_invalid\n"
	serveHomeRefused   = "farol backend: PROFILE_PATH_REFUSED\n"
)

// qualifiedHome is a private HOME below the repository's _output/tmp, whose
// ancestors the native profile policy accepts on every platform.
func qualifiedHome(t *testing.T) string {
	t.Helper()
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "_output", "tmp"))
	if err == nil {
		err = os.MkdirAll(parent, 0o700)
	}
	var home string
	if err == nil {
		home, err = os.MkdirTemp(parent, "serve-home-")
	}
	if err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(home) })
		home, err = filepath.EvalSymlinks(home)
	}
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// serveNative is a complete native launch over state without the flags named in
// without, followed by extra.
func serveNative(state string, without []string, extra ...string) []string {
	args := []string{"serve"}
	for _, flag := range []struct{ name, value string }{
		{"state-directory", state}, {"owner", "owner"}, {"computer", serveComputer}, {"home", "/nonexistent/home"},
	} {
		if !slices.Contains(without, flag.name) {
			args = append(args, "--"+flag.name+"="+flag.value)
		}
	}
	return append(args, extra...)
}

func privateState(t *testing.T) string {
	t.Helper()
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(state, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestApplicationRunPinsServeLaunchRefusals(t *testing.T) {
	type row struct {
		name        string
		args        []string
		code        int
		diagnostics string
	}
	silent := func(name string, args []string) row { return row{name, args, 2, ""} }
	said := func(name string, args []string, text string) row { return row{name, args, 2, text} }
	backend := func(name string, args []string, text string) row { return row{name, args, 1, text} }
	flagged := func(name, message string, args ...string) row {
		return row{name, append([]string{"serve"}, args...), 2, message + "Usage of serve:\n  " + applicationServeFlags}
	}
	without := func(names ...string) []string { return names }
	codex := []string{"--codex-read-host=codex", "--codex-read-temp=/nonexistent/tmp"}
	half := "--codex-read-host=codex"
	lifetime := []string{"--host-lifetime=host", "--child-launch=child"}
	native := func(extra ...string) []string { return serveNative(serveState, nil, extra...) }
	fresh := func(without []string, extra ...string) []string {
		return serveNative(serveState, without, append(append([]string{"--startup-mode=fresh"}, lifetime...), extra...)...)
	}
	bare := func(extra ...string) []string { return append([]string{"serve", "--profile=p1"}, extra...) }
	// Over a real state directory the launch's own checks and HOME come first.
	opened := func(without []string, extra ...string) []string {
		return serveNative(privateState(t), without, extra...)
	}

	rows := []row{
		// The flag package's own refusals.
		flagged("help", "", "-h"),
		flagged("missing-value", "flag needs an argument: -profile\n", "--profile"),
		flagged("bad-int", "invalid value \"abc\" for flag -shell-support-fd: parse error\n", "--shell-support-fd=abc"),
		flagged("bad-drain-bool", "invalid boolean value \"maybe\" for -previous-host-drain-confirmed: parse error\n", "--previous-host-drain-confirmed=maybe"),
		flagged("no-root-flag", "flag provided but not defined: -profile-root\n", "--profile-root=/nonexistent"),
		flagged("no-device-flag", "flag provided but not defined: -profile-device\n", "--profile-device=1"),
		flagged("no-inode-flag", "flag provided but not defined: -profile-inode\n", "--profile-inode=2"),
		flagged("no-store-mode-flag", "flag provided but not defined: -store-mode\n", "--store-mode=open"),
		flagged("no-mutations-flag", "flag provided but not defined: -settings-mutations\n", "--settings-mutations"),
		silent("positional", bare("extra")),
		silent("positional-after-native", native("extra")),

		silent("no-profile", []string{"serve"}),
		silent("empty-profile", []string{"serve", "--profile="}),
		silent("profile-with-state", native("--profile=p1")),
		backend("invalid-profile-without-state", []string{"serve", "--profile=bad id"}, "farol backend: invalid Identity\n"),

		silent("startup-empty", bare("--startup-mode=")),
		silent("startup-other", native("--startup-mode=Normal")),
		silent("shell-fd-1", native("--shell-support-fd=1")),
		silent("shell-fd-4", native("--shell-support-fd=4")),
		silent("shell-fd-negative", native("--shell-support-fd=-1")),
		backend("shell-fd-0", native("--shell-support-fd=0"), serveHomeRefused),

		// Without a state directory every native-only flag is out of place.
		silent("fresh-without-state", bare("--startup-mode=fresh", "--host-lifetime=host", "--child-launch=child")),
		silent("empty-state", serveNative("", nil)),
		silent("relative-state", serveNative("state", nil)),
		silent("repeated-state", native("--state-directory="+serveState)),
		silent("rootless-owner", bare("--owner=owner")),
		silent("rootless-computer", bare("--computer=computer")),
		silent("rootless-home", bare("--home=/nonexistent/home")),
		silent("rootless-host-lifetime", bare("--host-lifetime=host")),
		silent("rootless-child-launch", bare("--child-launch=child")),
		silent("rootless-drain", bare("--previous-host-drain-confirmed")),
		silent("rootless-shell", bare("--shell-support-fd=3")),

		// The Codex pair is all or nothing, once each, with a state directory.
		said("codex-host-only", native(half), serveCodexInvalid),
		said("codex-temp-only", native("--codex-read-temp=/nonexistent/tmp"), serveCodexInvalid),
		said("codex-other-host", native("--codex-read-host=other", "--codex-read-temp=/nonexistent/tmp"), serveCodexInvalid),
		said("codex-root-temp", native(half, "--codex-read-temp=/"), serveCodexInvalid),
		said("codex-twice", native(append(codex, half)...), serveCodexInvalid),
		said("codex-without-state", bare(codex...), serveCodexInvalid),
		backend("codex-pair", native(codex...), serveHomeRefused),

		// Refusal order.
		silent("positional-before-codex", native(half, "extra")),
		silent("startup-before-codex", native("--startup-mode=other", half)),
		silent("shell-fd-before-codex", native("--shell-support-fd=4", half)),
		said("codex-before-fresh", fresh(nil, half), serveCodexInvalid),
		silent("rootless-before-codex", bare("--owner=owner", half)),

		// A fresh start needs both lifetime identities and no drain witness. These
		// are Run's own, silent refusals.
		backend("fresh", fresh(nil), serveHomeRefused),
		silent("fresh-no-host-lifetime", fresh(nil, "--host-lifetime=")),
		silent("fresh-no-child-launch", fresh(nil, "--child-launch=")),
		silent("fresh-with-drain", fresh(nil, "--previous-host-drain-confirmed")),

		// The backend's own launch checks, HOME, then the state directory.
		backend("complete", native(), serveHomeRefused),
		backend("absent-state", serveNative(serveState, without("home"), "--home="+qualifiedHome(t)), serveStateRefused),
		backend("bad-computer", opened(without("computer"), "--computer=bad computer"), serveLaunchInvalid),
		backend("no-owner", opened(without("owner", "home"), "--home=home"), serveLaunchInvalid),
		backend("bad-owner", opened(without("owner", "home"), "--owner=bad owner"), serveLaunchInvalid),
		backend("no-home", opened(without("home")), serveLaunchInvalid),
		backend("relative-home", opened(without("home"), "--home=home"), serveLaunchInvalid),
		backend("host-lifetime-only", opened(without("home"), "--host-lifetime=host"), serveLaunchInvalid),
		backend("child-launch-only", opened(without("home"), "--child-launch=child"), serveLaunchInvalid),
		backend("absent-home", opened(nil), serveHomeRefused),
		backend("absent-home-without-computer", opened(without("computer"), lifetime...), serveHomeRefused),
	}
	for _, c := range rows {
		t.Run(c.name, func(t *testing.T) {
			var diagnostics bytes.Buffer
			// A refused profile reads the peer's handshake, and nothing else does.
			var in io.ReadCloser = applicationUntouched{}
			var out io.WriteCloser = applicationUntouched{}
			if c.diagnostics == serveStateRefused || c.diagnostics == serveHomeRefused || c.diagnostics == serveLaunchInvalid {
				in, out = &applicationInput{}, &applicationOutput{}
			}
			code := boot.Run(c.args, in, out, &diagnostics)
			if code != c.code || diagnostics.String() != c.diagnostics {
				t.Fatalf("boot.Run(%q) = %d, %q; want %d, %q", c.args, code, diagnostics.String(), c.code, c.diagnostics)
			}
		})
	}
}

const serveChildVariable = "FAROL_TEST_SERVE_CHILD"

func TestServeChildProcess(t *testing.T) {
	encoded := os.Getenv(serveChildVariable)
	if encoded == "" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(encoded), &args); err != nil {
		t.Fatal(err)
	}
	os.Exit(boot.Run(args, os.Stdin, os.Stdout, os.Stderr))
}

// serveChild runs serve in a child of this test binary with third as its
// inherited descriptor 3.
func serveChild(t *testing.T, args []string, third *os.File) (int, string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestServeChildProcess$")
	child.Env = []string{serveChildVariable + "=" + string(encoded), "PATH=/farol-no-external-toolchain", "LANG=C.UTF-8"}
	child.ExtraFiles = []*os.File{third}
	child.WaitDelay = time.Second
	var out, diagnostics bytes.Buffer
	child.Stdout, child.Stderr = &out, &diagnostics
	err = child.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q", out.String())
	}
	return child.ProcessState.ExitCode(), diagnostics.String()
}

// servePipe is a pipe holding data, its write end closed unless held open.
func servePipe(t *testing.T, data []byte, held bool) *os.File {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = read.Close(); _ = write.Close() })
	written := make(chan struct{})
	go func() {
		defer close(written)
		_, _ = write.Write(data) // A refused oversize read ends with a broken pipe.
		if !held {
			_ = write.Close()
		}
	}()
	// Unblock a writer whose reader never drained it, then join it.
	t.Cleanup(func() { _ = read.Close(); <-written })
	return read
}

// serveShell is the shared synthetic Shell metadata and the launch it binds.
func serveShell(t *testing.T) ([]byte, []string) {
	t.Helper()
	data, err := os.ReadFile("../../fixtures/shell-launch.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	// HOME is qualified and the profile's chain is not: accepted metadata
	// reaches the last refusal before anything is composed.
	shared := filepath.Join(privateState(t), "shared")
	state := filepath.Join(shared, "state")
	if err = os.Mkdir(shared, 0o700); err == nil {
		err = os.Chmod(shared, 0o775)
	}
	if err == nil {
		err = os.Mkdir(state, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	return fixture.Payload, serveNative(state, []string{"home"}, "--home="+qualifiedHome(t),
		"--host-lifetime=fixture-host", "--child-launch=fixture-child", "--shell-support-fd=3")
}

func TestApplicationRunReadsShellMetadataFromDescriptorThree(t *testing.T) {
	payload, args := serveShell(t)
	padded := func(size int) []byte {
		return append(append([]byte(nil), payload...), bytes.Repeat([]byte(" "), size-len(payload))...)
	}
	const limit = 256 * 1024
	replaced := func(old, new string) []string {
		out := slices.Clone(args)
		out[slices.Index(out, old)] = new
		return out
	}
	for _, c := range []struct {
		name        string
		args        []string
		data        []byte
		code        int
		diagnostics string
	}{
		// Accepted metadata reaches the check of the profile's chain.
		{"accepted", args, payload, 1, serveHomeRefused},
		{"accepted-hexadecimal-three", replaced("--shell-support-fd=3", "--shell-support-fd=0x3"), payload, 1, serveHomeRefused},
		{"at-the-limit", args, padded(limit), 1, serveHomeRefused},
		{"over-the-limit", args, padded(limit + 1), 2, serveShellInvalid},
		{"empty", args, nil, 2, serveShellInvalid},
		{"not-metadata", args, []byte("{}"), 2, serveShellInvalid},
		{"another-host-lifetime", replaced("--host-lifetime=fixture-host", "--host-lifetime=host"), payload, 2, serveShellInvalid},
		{"another-child", replaced("--child-launch=fixture-child", "--child-launch=child"), payload, 2, serveShellInvalid},
		// The backend's own launch checks come before anything is made or decoded.
		{"backend-checks-before-metadata", replaced("--owner=owner", "--owner="), []byte("{}"), 1, serveLaunchInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, diagnostics := serveChild(t, c.args, servePipe(t, c.data, false))
			if code != c.code || diagnostics != c.diagnostics {
				t.Fatalf("serve = %d, %q; want %d, %q", code, diagnostics, c.code, c.diagnostics)
			}
		})
	}
	t.Run("not-a-stream", func(t *testing.T) {
		name := filepath.Join(t.TempDir(), "metadata")
		if err := os.WriteFile(name, payload, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if code, diagnostics := serveChild(t, args, file); code != 2 || diagnostics != serveShellInvalid {
			t.Fatalf("serve = %d, %q", code, diagnostics)
		}
	})
	t.Run("stalled", func(t *testing.T) {
		started := time.Now()
		code, diagnostics := serveChild(t, args, servePipe(t, payload, true))
		if elapsed := time.Since(started); code != 2 || diagnostics != serveShellInvalid || elapsed < 2*time.Second || elapsed > 20*time.Second {
			t.Fatalf("serve = %d, %q after %v", code, diagnostics, elapsed)
		}
	})
}

// The descriptor is read only after every flag check, and only when asked for:
// each refusal here leaves the bytes in the pipe.
func TestApplicationRunLeavesDescriptorThreeUnread(t *testing.T) {
	payload, args := serveShell(t)
	with := func(extra ...string) []string { return append(slices.Clone(args), extra...) }
	for _, c := range []struct {
		name        string
		args        []string
		code        int
		diagnostics string
	}{
		{"not-asked", with("--shell-support-fd=0"), 1, serveHomeRefused},
		{"unknown-flag", with("--unknown"), 2, "flag provided but not defined: -unknown\nUsage of serve:\n  " + applicationServeFlags},
		{"startup-mode", with("--startup-mode=other"), 2, ""},
		{"codex-half", with("--codex-read-host=codex"), 2, serveCodexInvalid},
		{"fresh-with-drain", with("--startup-mode=fresh", "--previous-host-drain-confirmed"), 2, ""},
		{"profile", with("--profile=p1"), 2, ""},
		{"second-state", with("--state-directory=/state"), 2, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			read := servePipe(t, payload, false)
			code, diagnostics := serveChild(t, c.args, read)
			if code != c.code || diagnostics != c.diagnostics {
				t.Fatalf("serve = %d, %q; want %d, %q", code, diagnostics, c.code, c.diagnostics)
			}
			// The child shares the pipe's mode, so bound this read too.
			if err := read.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if left, err := io.ReadAll(read); err != nil || !bytes.Equal(left, payload) {
				t.Fatalf("%d bytes left of %d, %v", len(left), len(payload), err)
			}
		})
	}
}

// A real state directory shows what each launch flag and its profile select:
// the store's owner and Computer, the host lifetime and the startup mode.
func TestApplicationRunServesAPrivateProfile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("serve composes computer adapters that are macOS only")
	}
	for _, sequence := range serveSequences {
		t.Run(sequence.name, func(t *testing.T) {
			state := serveDirectory(t)
			for _, step := range sequence.steps {
				var before map[string]string
				if sequence.keeps && step.code != 0 {
					before = profileFiles(t, state)
				}
				args := append([]string{"serve", "--state-directory=" + state, "--home=" + state}, strings.Fields(step.args)...)
				in, out := &applicationInput{}, &applicationOutput{}
				var diagnostics bytes.Buffer
				code := boot.Run(args, in, out, &diagnostics)
				if code != step.code || diagnostics.String() != step.diagnostics || out.Len() != 0 {
					t.Errorf("%s (%s): serve = %d, %q, %q; want %d, %q", step.name, step.args, code, out.String(), diagnostics.String(), step.code, step.diagnostics)
				}
				if before != nil {
					if after := profileFiles(t, state); !maps.Equal(before, after) {
						t.Errorf("%s (%s): the refused start changed the profile: %q, now %q", step.name, step.args, before, after)
					}
				}
			}
		})
	}
}

type serveStep struct {
	name        string
	args        string
	code        int
	diagnostics string
}

const (
	serveStoreRefused   = "farol backend: COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)\n"
	serveJournalRefused = "farol backend: CHAT_JOURNAL_REFUSED\n"
	serveHandoffRefused = "farol backend: CHAT_HANDOFF_REFUSED\n"
	serveOwned          = "--owner=owner --computer=" + serveComputer
)

var serveSequences = []struct {
	name string
	// keeps says that no refused step of the sequence changes a file.
	keeps bool
	steps []serveStep
}{
	{"binding and store mode", true, []serveStep{
		{"first start", serveOwned, 0, ""},
		// The access store opens; the strict journal owner does not reopen.
		{"reopen", serveOwned, 1, serveJournalRefused},
		{"reopen for the recorded computer", "--owner=owner", 1, serveJournalRefused},
		{"open by another owner", "--owner=other --computer=" + serveComputer, 1, serveStoreRefused},
		{"open by another computer", "--owner=owner --computer=other", 1, "farol backend: native_profile_storage_invalid\n"},
	}},
	{"host lifetime", false, []serveStep{
		{"first start", serveOwned + " --host-lifetime=host-1 --child-launch=child-1", 0, ""},
		{"successor without a drain", serveOwned + " --host-lifetime=host-2 --child-launch=child-2", 1, serveHandoffRefused},
		{"successor with a drain confirmed", serveOwned + " --host-lifetime=host-3 --child-launch=child-3 --previous-host-drain-confirmed", 1, serveHandoffRefused},
		{"fresh session", serveOwned + " --host-lifetime=host-4 --child-launch=child-4 --startup-mode=fresh", 0, ""},
	}},
}

// profileFiles is every entry below root: a file with its bytes, a link with its
// target. An empty lock file is left out, as a start makes it to take its lock.
func profileFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		held := entry.Type().String()
		switch {
		case entry.Type().IsRegular():
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if len(raw) == 0 && strings.HasSuffix(path, ".lock") {
				return nil
			}
			held += string(raw)
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			held += target
		}
		files[path] = held
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// serveDirectory creates a private state directory under the repository's
// _output/tmp, which the native profile policy accepts, unlike a world-writable
// system temp ancestor.
func serveDirectory(t *testing.T) string {
	t.Helper()
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "_output", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	created, err := os.MkdirTemp(parent, "serve-launch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(created); err != nil {
			t.Error(err)
		}
	})
	state, err := filepath.EvalSymlinks(created)
	if err != nil {
		t.Fatal(err)
	}
	return state
}
