package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/boot"
)

// These tests pin the one-shot command dispatch of boot.Run: which first tokens are
// recognised, and the exit code, stdout bytes and diagnostics bytes of every
// command and of serve on inputs that are refused before any filesystem,
// descriptor or network effect. They are characterization of today's behavior;
// a later change of the dispatch mechanism must keep every row byte-identical.
//
// Not pinned, and why: the closed and live release helper with no extra
// argument adopt inherited descriptors 3 to 6 (in a test process that closes
// the runtime's own poller descriptor); publish-installed-slot-binding with
// valid arguments reads descriptor 3 (its own child-process tests below);
// inspect-native-state with a valid binding opens the profile;
// run-install-release-swap with valid flags is pinned only up to its refusal of
// the staged directory, before it opens /Applications; serve with a valid
// profile starts the server.

const (
	desktopLauncherCommand     = "run-desktop-launcher"
	closedReleaseHelperCommand = "run-closed-release-helper"
	liveReleaseHelperCommand   = "run-live-release-helper"
)

const applicationUsage = "usage: farol serve --profile <id>\n"

// applicationCommands lists every one-shot command in dispatch order.
var applicationCommands = []string{
	desktopLauncherCommand,
	closedReleaseHelperCommand,
	liveReleaseHelperCommand,
	"discover-preserved-profile",
	"observe-preserved-profile",
	"prepare-preserved-recovery",
	"publish-installed-slot-binding",
	"prepare-empty-recovery",
	"inspect-empty-recovery",
	"inspect-prepared-empty-recovery",
	"prepare-installed-empty-recovery",
	"inspect-native-state",
	"inspect-terminated-profile",
	"record-native-terminal",
	"run-install-release-swap",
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
	// The helpers refuse any extra argument before touching a descriptor.
	refuse(closedReleaseHelperCommand, nil, &applicationCase{code: 2, diagnostics: "usage: farol " + closedReleaseHelperCommand + "\n"}, nil)
	refuse(liveReleaseHelperCommand, nil, &applicationCase{code: 2, diagnostics: "usage: farol " + liveReleaseHelperCommand + "\n"}, nil)
	for _, command := range []string{"discover-preserved-profile", "observe-preserved-profile", "prepare-preserved-recovery", "prepare-empty-recovery"} {
		refuse(command, silent, silentExtra, nil, stdinCases(applicationBinding(applicationDevRoot), "")...)
	}
	refuse("prepare-installed-empty-recovery", silent, silentExtra, nil, stdinCases(applicationBinding(applicationInstalledRoot), "")...)
	refuse("publish-installed-slot-binding", silent, silentExtra, nil,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64)}, code: 2},
		applicationCase{name: "short-build", args: []string{"--build-id", "development"}, code: 2},
	)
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
	refuse("run-install-release-swap",
		&applicationCase{code: 2, diagnostics: "INSTALL_INPUT_INVALID\n"},
		&applicationCase{code: 2, diagnostics: "INSTALL_INPUT_INVALID\n"},
		&applicationCase{code: 2, diagnostics: applicationUnknownFlag("run-install-release-swap", "-evidence string\n    \tprivate attempt evidence\n  -installed string\n    \tcanonical installation slot\n  -manifest string\n    \tverified release manifest\n  -staged-app string\n    \tprivate staged bundle\n") + "INSTALL_INPUT_INVALID\n"})
	// serve stays in Run after the one-shot commands; its flag refusals pin it.
	refuse("serve", silent, silentExtra,
		&applicationCase{code: 2, diagnostics: applicationUnknownFlag("serve", applicationServeFlags)})
	return cases
}

// applicationUnknownFlag is the flag package's refusal of -unknown for a set.
func applicationUnknownFlag(set, flags string) string {
	return "flag provided but not defined: -unknown\nUsage of " + set + ":\n  " + flags
}

const applicationServeFlags = "-child-launch string\n    \texact child launch identity\n" +
	"  -codex-read-host value\n    \toptional trusted selected Codex host slot; requires codex-read-temp\n" +
	"  -codex-read-temp value\n    \texact canonical trusted temp parent for the optional Codex read selection\n" +
	"  -computer string\n    \ttrusted current Computer identity\n" +
	"  -home string\n    \texplicit independent selected HOME\n" +
	"  -host-lifetime string\n    \ttrusted initiating host lifetime\n" +
	"  -owner string\n    \ttrusted current owner identity\n" +
	"  -previous-host-drain-confirmed\n    \ttrusted exact-profile previous host drain witness; never inferred from journal\n" +
	"  -profile string\n    \texact backend profile ID\n" +
	"  -profile-device string\n    \tselected root device, canonical decimal\n" +
	"  -profile-inode string\n    \tselected root inode, canonical decimal\n" +
	"  -profile-root string\n    \tselected existing physical private profile root\n" +
	"  -settings-mutations\n    \tqualified version 2 profile mutation storage; no migration\n" +
	"  -shell-support-fd int\n    \toptional inherited trusted Shell metadata descriptor; only 3 is supported\n" +
	"  -startup-mode string\n    \tnormal runtime or fresh start (default \"normal\")\n" +
	"  -store-mode string\n    \tknown first create or existing open; no fallback\n"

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
		{"run-install-release-swap2"},
		{"publish-installed-slot-binding "},
		{"PUBLISH-INSTALLED-SLOT-BINDING"},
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
	// Each of the 15 names is dispatched to its command, never to the usage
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
	if len(applicationCommands) != 15 {
		t.Errorf("commands = %d, want 15", len(applicationCommands))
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

// installManifest is a complete stable release manifest.
func installManifest(t *testing.T) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"schema": "farol.github-release/1", "repository": "legrch/farol",
		"channel": "stable", "product": "Farol", "bundleId": "io.github.legrch.farol",
		"version": "0.5.20", "buildVersion": "76", "sourceCommit": strings.Repeat("a", 40),
		"sourceTreeDigest": strings.Repeat("b", 64), "buildId": strings.Repeat("c", 64),
		"artifactSha256": strings.Repeat("d", 64), "archiveSha256": strings.Repeat("e", 64),
		"archiveName": "Farol-0.5.20-darwin-arm64.zip", "archiveSize": 1024,
		"platform": "darwin", "arch": "arm64", "signing": "unsigned",
		"notarized": false, "sourceDirty": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestApplicationRunInstallSwapRefusesInOrderBeforeApplications(t *testing.T) {
	// With valid flags the swap refuses in this order before it opens
	// /Applications: the extracted target backend, the private evidence, the
	// manifest, then the staged bundle directory. Each refusal exits 1 with its
	// code on diagnostics and nothing on stdout. The test executable is linked
	// into the evidence only to reach the later refusals; no row reaches the
	// custody, profile, slot, process or namespace steps.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	valid := installManifest(t)
	for _, c := range []struct {
		name, backend string
		mode          os.FileMode
		manifest      []byte
		linkedStage   bool
		want          string
	}{
		{"no extracted backend", "", 0700, valid, false, "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"copied backend", "copy", 0700, valid, false, "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"linked backend path", "symlink", 0700, valid, false, "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"shared evidence", "link", 0750, valid, false, "INSTALL_PRIVATE_DIRECTORY_INVALID"},
		{"shared evidence before invalid manifest", "link", 0750, nil, false, "INSTALL_PRIVATE_DIRECTORY_INVALID"},
		{"missing manifest", "link", 0700, nil, false, "INSTALL_MANIFEST_INVALID"},
		{"invalid manifest before missing stage", "link", 0700, []byte("{}"), false, "INSTALL_MANIFEST_INVALID"},
		{"missing stage", "link", 0700, valid, false, "INSTALL_DIRECTORY_UNAVAILABLE"},
		{"linked stage", "link", 0700, valid, true, "INSTALL_DIRECTORY_UNAVAILABLE"},
	} {
		t.Run(c.name, func(t *testing.T) {
			evidence := t.TempDir()
			if c.backend != "" {
				dir := filepath.Join(evidence, "extracted", "Farol.app", "Contents", "Resources", "app")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				backend := filepath.Join(dir, "farol-backend")
				var err error
				switch c.backend {
				case "copy":
					err = os.WriteFile(backend, []byte("not the running executable"), 0700)
				case "symlink":
					err = os.Symlink(self, backend)
				case "link":
					if err = os.Link(self, backend); err != nil {
						t.Skipf("the running executable cannot be linked into the evidence: %v", err)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if c.manifest != nil {
				if err := os.WriteFile(filepath.Join(evidence, "farol-release.json"), c.manifest, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if c.linkedStage {
				if err := os.Symlink(t.TempDir(), filepath.Join(evidence, "staged.app")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(evidence, c.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(evidence, 0700) })
			want := c.want + "\n"
			if runtime.GOOS != "darwin" {
				want = "INSTALL_PLATFORM_UNSUPPORTED\n"
			}
			args := []string{"run-install-release-swap", "--staged-app", filepath.Join(evidence, "staged.app"), "--manifest", filepath.Join(evidence, "farol-release.json"), "--installed", "/Applications/Farol.app", "--evidence", evidence}
			out := &applicationOutput{}
			var diagnostics bytes.Buffer
			code := boot.Run(args, applicationUntouched{}, out, &diagnostics)
			if code != 1 || out.Len() != 0 || out.closes != 0 || diagnostics.String() != want {
				t.Fatalf("code=%d stdout=%q diagnostics=%q, want 1, nothing and %q", code, out.String(), diagnostics.String(), want)
			}
		})
	}
}

func TestInstalledSlotBindingChildProcess(t *testing.T) {
	const childFlag = "FAROL_TEST_SLOT_BINDING_CHILD"
	const build = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if os.Getenv(childFlag) == "1" {
		boot.BuildID = build
		os.Exit(boot.Run([]string{"publish-installed-slot-binding", "--build-id", build}, os.Stdin, os.Stdout, os.Stderr))
	}
	// Execute this built Go test process with the actual inherited fd3/fd4 CLI
	// protocol and no usable PATH. This is not a packaged application process.
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	data, err := os.ReadFile("../../../modules/release/infra/native/slotbinding/testdata/slot-binding.bytes")
	if err != nil {
		write.Close()
		t.Fatal(err)
	}
	if _, err := write.Write(data); err != nil {
		write.Close()
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestInstalledSlotBindingChildProcess$")
	child.Env = []string{childFlag + "=1", "PATH=/farol-no-external-toolchain", "LANG=C.UTF-8"}
	child.ExtraFiles = []*os.File{read, directory}
	child.WaitDelay = time.Second
	var out, diagnostics bytes.Buffer
	child.Stdout, child.Stderr = &out, &diagnostics
	if err := child.Run(); err != nil || out.String() != "SLOT_BINDING_OK\n" || diagnostics.Len() != 0 {
		t.Fatalf("child=%v output=%q diagnostics=%q", err, out.String(), diagnostics.String())
	}
	actual, err := os.ReadFile(filepath.Join(root, "slot-binding.json"))
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatal("child did not publish canonical bytes", err)
	}
	if _, err := directory.Stat(); err != nil {
		t.Fatal("child closed original parent descriptor", err)
	}
}

// The whole command reads fd3 under its own 3 s deadline, started when the
// command starts: an input that never ends is 70 after that bound.
func TestInstalledSlotBindingBoundsAStalledInput(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestInstalledSlotBindingChildProcess$")
	child.Env = []string{"FAROL_TEST_SLOT_BINDING_CHILD=1", "PATH=/farol-no-external-toolchain", "LANG=C.UTF-8"}
	child.ExtraFiles = []*os.File{read, directory}
	child.WaitDelay = time.Second
	var out, diagnostics bytes.Buffer
	child.Stdout, child.Stderr = &out, &diagnostics
	started := time.Now()
	err = child.Run()
	elapsed := time.Since(started)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 70 || out.Len() != 0 || diagnostics.String() != "installed slot binding refused or unconfirmed\n" {
		t.Fatalf("child=%v output=%q diagnostics=%q", err, out.String(), diagnostics.String())
	}
	if elapsed < 3*time.Second || elapsed > 20*time.Second {
		t.Fatal("deadline", elapsed)
	}
}
