package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	slotcommand "github.com/legrch/farol/apps/engine/modules/release/command/slot"
	updatercommand "github.com/legrch/farol/apps/engine/modules/release/command/updater"
)

// These tests pin the one-shot command dispatch of boot.Run: which first tokens are
// recognised, and the exit code, stdout bytes and diagnostics bytes of every
// command and of serve on inputs that are refused before any filesystem,
// descriptor or network effect. They are characterization of today's behavior;
// a later change of the dispatch mechanism must keep every row byte-identical.
//
// Not pinned here, and why: the closed and live release helper with no extra
// argument adopt inherited descriptors 3 to 6 (in a test process that closes
// the runtime's own poller descriptor), and publish-installed-slot-binding with
// valid arguments reads descriptor 3 (both have child-process tests below);
// inspect-native-state with a valid binding opens the profile;
// run-install-release-swap with valid flags is pinned only up to its refusal of
// the staged directory, before it opens /Applications; serve with a valid
// profile starts the server.

const (
	desktopLauncherCommand     = "run-desktop-launcher"
	closedReleaseHelperCommand = "run-closed-release-helper"
	ownedReleaseHelperCommand  = "run-owned-release-helper"
	liveReleaseHelperCommand   = "run-live-release-helper"
)

const applicationUsage = "usage: farol serve --profile <id>\n"

// applicationCommands lists every one-shot command in dispatch order.
var applicationCommands = []string{
	desktopLauncherCommand,
	closedReleaseHelperCommand,
	ownedReleaseHelperCommand,
	liveReleaseHelperCommand,
	updatercommand.InstallationName,
	"discover-preserved-profile",
	"observe-preserved-profile",
	"prepare-preserved-recovery",
	"publish-installed-slot-binding",
	"publish-local-record",
	"retire-interrupted-download",
	"settle-local-download",
	"retire-local-download",
	"discard-verified-extraction",
	"place-verified-update",
	"prepare-empty-recovery",
	"inspect-empty-recovery",
	"inspect-prepared-empty-recovery",
	"prepare-installed-empty-recovery",
	"inspect-native-state",
	"inspect-terminated-profile",
	"record-native-terminal",
	"run-install-release-swap",
	"export-support",
	"computer-mcp",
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
	refuse(ownedReleaseHelperCommand, nil, &applicationCase{code: 2, diagnostics: "usage: farol " + ownedReleaseHelperCommand + "\n"}, nil)
	refuse(liveReleaseHelperCommand, nil, &applicationCase{code: 2, diagnostics: "usage: farol " + liveReleaseHelperCommand + "\n"}, nil)
	for _, command := range []string{"discover-preserved-profile", "observe-preserved-profile", "prepare-preserved-recovery", "prepare-empty-recovery"} {
		refuse(command, silent, silentExtra, nil, stdinCases(applicationBinding(applicationDevRoot), "")...)
	}
	refuse("prepare-installed-empty-recovery", silent, silentExtra, nil, stdinCases(applicationBinding(applicationInstalledRoot), "")...)
	refuse("publish-installed-slot-binding", silent, silentExtra, nil,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64)}, code: 2},
		applicationCase{name: "short-build", args: []string{"--build-id", "development"}, code: 2},
	)
	const badPlacement = "UPDATE_PLACEMENT_INPUT_INVALID\n"
	invalidPlacement := &applicationCase{code: 2, diagnostics: badPlacement}
	refuse("place-verified-update", invalidPlacement, invalidPlacement, invalidPlacement,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64), "--ready-sha256", strings.Repeat("a", 64)}, code: 2, diagnostics: badPlacement},
		applicationCase{name: "short-build", args: []string{"--build-id", "development", "--ready-sha256", strings.Repeat("a", 64)}, code: 2, diagnostics: badPlacement},
	)
	const badExtraction = "UPDATE_EXTRACTION_INPUT_INVALID\n"
	invalidExtraction := &applicationCase{code: 2, diagnostics: badExtraction}
	refuse("discard-verified-extraction", invalidExtraction, invalidExtraction, invalidExtraction,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64)}, code: 2, diagnostics: badExtraction},
		applicationCase{name: "short-build", args: []string{"--build-id", "development"}, code: 2, diagnostics: badExtraction},
	)
	const badPublication = "LOCAL_RECORD_INPUT_INVALID\n"
	invalidPublication := &applicationCase{code: 2, diagnostics: badPublication}
	refuse("publish-local-record", invalidPublication, invalidPublication, invalidPublication,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64)}, code: 2, diagnostics: badPublication},
		applicationCase{name: "short-build", args: []string{"--build-id", "development"}, code: 2, diagnostics: badPublication},
	)
	const badInterrupted = "INTERRUPTED_DOWNLOAD_INPUT_INVALID\n"
	invalidInterrupted := &applicationCase{code: 2, diagnostics: badInterrupted}
	refuse("retire-interrupted-download", invalidInterrupted, invalidInterrupted, invalidInterrupted,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64)}, code: 2, diagnostics: badInterrupted},
		applicationCase{name: "short-build", args: []string{"--build-id", "development"}, code: 2, diagnostics: badInterrupted},
	)
	const badSettlement = "LOCAL_DOWNLOAD_SETTLEMENT_INPUT_INVALID\n"
	invalidSettlement := &applicationCase{code: 2, diagnostics: badSettlement}
	refuse("settle-local-download", invalidSettlement, invalidSettlement, invalidSettlement,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64), "--ready-sha256", strings.Repeat("a", 64)}, code: 2, diagnostics: badSettlement},
		applicationCase{name: "short-build", args: []string{"--build-id", "development", "--ready-sha256", strings.Repeat("a", 64)}, code: 2, diagnostics: badSettlement},
		applicationCase{name: "invalid-ready", args: []string{"--build-id", strings.Repeat("0", 64), "--ready-sha256", strings.Repeat("B", 64)}, code: 2, diagnostics: badSettlement},
	)
	const badRetirement = "LOCAL_DOWNLOAD_INPUT_INVALID\n"
	invalidRetirement := &applicationCase{code: 2, diagnostics: badRetirement}
	refuse("retire-local-download", invalidRetirement, invalidRetirement, invalidRetirement,
		applicationCase{name: "wrong-build", args: []string{"--build-id", strings.Repeat("0", 64)}, code: 2, diagnostics: badRetirement},
		applicationCase{name: "short-build", args: []string{"--build-id", "development"}, code: 2, diagnostics: badRetirement},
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
	// serve is a table entry too, owned by apps/engine/modules/computer/command/launch.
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
	"  -desktop-lifetime-fds string\n    \toptional inherited lifetime pipes of the desktop launcher; only 4,5 is supported\n" +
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
	"  -state-directory value\n    \toptional desktop state directory of the live tasks and the promotion lease\n" +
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
	if len(applicationCommands) != 25 {
		t.Errorf("commands = %d, want 25", len(applicationCommands))
	}
}

// The helper alone cannot qualify a target for closed updates. Source dispatch
// detects registration only and never proves protocol compatibility or authorization.
// The closed update is a command of the engine, and without a valid request it
// changes nothing. No request here is valid: it would act for this account.
func TestClosedUpdateRegistrationBoundary(t *testing.T) {
	if updatercommand.OwnedName != ownedReleaseHelperCommand || updatercommand.InstallationName != "apply-closed-release" {
		t.Fatal("command names", updatercommand.OwnedName, updatercommand.InstallationName)
	}
	const usage = "usage: farol-backend apply-closed-release --input <absolute JSON file> --sha256 <its digest>\n"
	home := t.TempDir()
	t.Setenv("HOME", home)
	digest := strings.Repeat("0", 64)
	for name, args := range map[string][]string{
		"none":           nil,
		"another":        {"unexpected"},
		"no digest":      {"--input", home + "/request.json"},
		"invalid digest": {"--input", home + "/request.json", "--sha256", "0"},
		"help and more":  {"--help", "--input"},
	} {
		var diagnostics bytes.Buffer
		if code := boot.Run(append([]string{updatercommand.InstallationName}, args...), applicationUntouched{}, applicationUntouched{}, &diagnostics); code != 2 || !strings.HasPrefix(diagnostics.String(), usage) {
			t.Errorf("%s: %d, %q", name, code, diagnostics.String())
		}
	}
	for path, refusal := range map[string]string{home + "/request.json": "INPUT_UNSAFE", "request.json": "ARGUMENTS_INVALID"} {
		var out applicationOutput
		var diagnostics bytes.Buffer
		code := boot.Run([]string{updatercommand.InstallationName, "--input", path, "--sha256", digest}, applicationUntouched{}, &out, &diagnostics)
		want := `{"schema":"farol.closed-update-result/2","status":"refused","code":"UPDATE_SUPERVISOR_` + refusal + `"}` + "\n"
		if code != 2 || out.String() != want || diagnostics.Len() != 0 {
			t.Errorf("%s: %d, %q, %q", path, code, out.String(), diagnostics.String())
		}
	}
	var out applicationOutput
	if code := boot.Run([]string{updatercommand.InstallationName, "--help"}, applicationUntouched{}, &out, io.Discard); code != 0 || !strings.HasPrefix(out.String(), usage) {
		t.Errorf("help: %d, %q", code, out.String())
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatal("changed the home", entries, err)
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
	data, err := os.ReadFile("../../../apps/engine/modules/release/infra/native/slot/testdata/slot-binding.bytes")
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

// updaterHelperDescriptors counts the inherited descriptors of each updater
// helper, from 3 up: request, acknowledgement and, for the closed one, the
// lease and the continuation. Only the owned entry adds fd7–9 separately.
var updaterHelperDescriptors = map[string]int{closedReleaseHelperCommand: 4, ownedReleaseHelperCommand: 4, liveReleaseHelperCommand: 2}

func TestUpdaterHelperChildProcess(t *testing.T) {
	if command := os.Getenv("FAROL_TEST_UPDATER_HELPER_CHILD"); command != "" {
		code := boot.Run([]string{command}, os.Stdin, os.Stdout, os.Stderr)
		if command == ownedReleaseHelperCommand {
			for _, fd := range []int{3, 4, 6} {
				var st syscall.Stat_t
				if syscall.Fstat(fd, &st) != syscall.EBADF {
					os.Exit(81)
				}
			}
		}
		os.Exit(code)
	}
}

// The owned helper also retains the two lifetime locks until it exits.
// These disposable files model inherited claims, not an installed profile.
func ownedLifetimes(t *testing.T) []*os.File {
	t.Helper()
	var held []*os.File
	dir := t.TempDir()
	for _, name := range []string{"access", "members"} {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		held = append(held, f)
	}
	return held
}

// Each updater helper takes the request it was handed: a request that is no
// protocol message is read whole and answered as unknown, before any effect.
// A command built over the other helper's dependencies would print the same
// line with its request unread.
func TestApplicationRunUpdaterHelpersTakeTheirOwnRequest(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for command, count := range updaterHelperDescriptors {
		t.Run(command, func(t *testing.T) {
			var reads, writes []*os.File
			for range count {
				read, write, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer read.Close()
				defer write.Close()
				reads, writes = append(reads, read), append(writes, write)
			}
			if _, err := writes[0].Write([]byte("{}\n")); err != nil {
				t.Fatal(err)
			}
			if err := writes[0].Close(); err != nil {
				t.Fatal(err)
			}
			// The child reads descriptor 3 and 5 and 6 as handed over and
			// writes to descriptor 4, the acknowledgement.
			files := append([]*os.File(nil), reads...)
			files[1] = writes[1]
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, executable, "-test.run=^TestUpdaterHelperChildProcess$")
			child.Env = []string{"FAROL_TEST_UPDATER_HELPER_CHILD=" + command, "PATH=/farol-no-external-toolchain", "LANG=C.UTF-8"}
			if command == ownedReleaseHelperCommand {
				// The malformed request stops before route/lock admission.
				slot, err := os.Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer slot.Close()
				files = append(files, ownedLifetimes(t)...)
				files = append(files, slot)
			}
			child.ExtraFiles = files
			child.WaitDelay = time.Second
			var out, diagnostics bytes.Buffer
			child.Stdout, child.Stderr = &out, &diagnostics
			err := child.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 79 || out.String() != `{"phase": "unknown", "error": "internal"}`+"\n" || diagnostics.Len() != 0 {
				t.Fatalf("child=%v output=%q diagnostics=%q", err, out.String(), diagnostics.String())
			}
			if rest, err := io.ReadAll(reads[0]); err != nil || len(rest) != 0 {
				t.Fatalf("request left unread: %q, %v", rest, err)
			}
		})
	}
}

// serve's launch arguments below name nothing that exists: a launch that passes
// every flag check is refused by the backend before anything is created.
const (
	serveRoot          = "/nonexistent/farol-serve/root"
	serveCodexInvalid  = "CODEX_READ_LAUNCH_INVALID\n"
	serveShellInvalid  = "SHELL_LAUNCH_METADATA_INVALID\n"
	serveLaunchInvalid = "farol backend: PROFILE_BINDING_INVALID\n"
	serveRootRefused   = "farol backend: CHAT_HANDOFF_REFUSED\n"
)

// serveNative is a complete native launch without the flags named in without,
// followed by extra.
func serveNative(without []string, extra ...string) []string {
	args := []string{"serve"}
	for _, flag := range []struct{ name, value string }{
		{"profile", "p1"}, {"profile-root", serveRoot}, {"profile-device", "1"}, {"profile-inode", "2"},
		{"owner", "owner"}, {"computer", "computer"}, {"home", "/nonexistent/home"}, {"store-mode", "create"},
	} {
		if !slices.Contains(without, flag.name) {
			args = append(args, "--"+flag.name+"="+flag.value)
		}
	}
	return append(args, extra...)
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
	fresh := func(without []string, extra ...string) []string {
		return serveNative(without, append(append([]string{"--startup-mode=fresh"}, lifetime...), extra...)...)
	}
	bare := func(extra ...string) []string { return append([]string{"serve", "--profile=p1"}, extra...) }

	rows := []row{
		// The flag package's own refusals.
		flagged("help", "", "-h"),
		flagged("missing-value", "flag needs an argument: -profile\n", "--profile"),
		flagged("bad-int", "invalid value \"abc\" for flag -shell-support-fd: parse error\n", "--shell-support-fd=abc"),
		flagged("bad-bool", "invalid boolean value \"maybe\" for -settings-mutations: parse error\n", "--settings-mutations=maybe"),
		flagged("bad-drain-bool", "invalid boolean value \"maybe\" for -previous-host-drain-confirmed: parse error\n", "--previous-host-drain-confirmed=maybe"),
		silent("positional", bare("extra")),
		silent("positional-after-native", serveNative(nil, "extra")),

		silent("no-profile", serveNative(without("profile"))),
		silent("empty-profile", serveNative(without("profile"), "--profile=")),
		backend("invalid-profile-without-root", []string{"serve", "--profile=bad id"}, "farol backend: invalid Identity\n"),

		silent("startup-empty", bare("--startup-mode=")),
		silent("startup-other", serveNative(nil, "--startup-mode=Normal")),
		silent("lifetime-fds-other", serveNative(nil, "--desktop-lifetime-fds=5,4")),
		silent("lifetime-fds-rootless", bare("--desktop-lifetime-fds=4,5")),
		silent("shell-fd-1", serveNative(nil, "--shell-support-fd=1")),
		silent("shell-fd-4", serveNative(nil, "--shell-support-fd=4")),
		silent("shell-fd-negative", serveNative(nil, "--shell-support-fd=-1")),
		backend("shell-fd-0", serveNative(nil, "--shell-support-fd=0"), serveRootRefused),

		// Without a profile root every native-only flag is out of place.
		silent("fresh-without-root", bare("--startup-mode=fresh", "--store-mode=open", "--host-lifetime=host", "--child-launch=child")),
		silent("empty-root-is-no-root", serveNative(without("profile-root"), "--profile-root=")),
		silent("rootless-device", bare("--profile-device=1")),
		silent("rootless-inode", bare("--profile-inode=2")),
		silent("rootless-owner", bare("--owner=owner")),
		silent("rootless-computer", bare("--computer=computer")),
		silent("rootless-home", bare("--home=/nonexistent/home")),
		silent("rootless-store-mode", bare("--store-mode=open")),
		silent("rootless-host-lifetime", bare("--host-lifetime=host")),
		silent("rootless-child-launch", bare("--child-launch=child")),
		silent("rootless-drain", bare("--previous-host-drain-confirmed")),
		silent("rootless-mutations", bare("--settings-mutations")),
		silent("rootless-shell", bare("--shell-support-fd=3")),

		// The Codex pair is all or nothing, once each, with a native root.
		said("codex-host-only", serveNative(nil, half), serveCodexInvalid),
		said("codex-temp-only", serveNative(nil, "--codex-read-temp=/nonexistent/tmp"), serveCodexInvalid),
		said("codex-other-host", serveNative(nil, "--codex-read-host=other", "--codex-read-temp=/nonexistent/tmp"), serveCodexInvalid),
		said("codex-root-temp", serveNative(nil, half, "--codex-read-temp=/"), serveCodexInvalid),
		said("codex-twice", serveNative(nil, append(codex, half)...), serveCodexInvalid),
		said("codex-without-root", bare(codex...), serveCodexInvalid),
		backend("codex-pair", serveNative(nil, codex...), serveRootRefused),

		// Refusal order.
		silent("profile-before-codex", serveNative(without("profile"), half)),
		silent("positional-before-codex", serveNative(nil, half, "extra")),
		silent("startup-before-codex", serveNative(nil, "--startup-mode=other", half)),
		silent("shell-fd-before-codex", serveNative(nil, "--shell-support-fd=4", half)),
		said("codex-before-fresh", fresh(without("store-mode"), half), serveCodexInvalid),
		said("codex-before-device", serveNative(without("profile-device"), half), serveCodexInvalid),
		said("codex-before-rootless", bare("--owner=owner", half), serveCodexInvalid),

		// A fresh start needs a known store mode, both lifetime identities and no
		// drain witness. These are Run's own, silent refusals.
		backend("fresh-create", fresh(nil), serveRootRefused),
		backend("fresh-open", fresh(without("store-mode"), "--store-mode=open"), serveRootRefused),
		silent("fresh-no-store-mode", fresh(without("store-mode"))),
		silent("fresh-other-store-mode", fresh(without("store-mode"), "--store-mode=other")),
		silent("fresh-no-host-lifetime", fresh(nil, "--host-lifetime=")),
		silent("fresh-no-child-launch", fresh(nil, "--child-launch=")),
		silent("fresh-with-drain", fresh(nil, "--previous-host-drain-confirmed")),

		// The root identity is a canonical, non-zero, unsigned decimal.
		backend("largest-identity", serveNative(without("profile-device", "profile-inode"), "--profile-device=18446744073709551615", "--profile-inode=18446744073709551615"), serveRootRefused),

		// The backend's own launch checks, then the root itself.
		backend("complete", serveNative(nil), serveRootRefused),
		backend("normal-mode", serveNative(nil, "--startup-mode=normal"), serveRootRefused),
		backend("store-open", serveNative(without("store-mode"), "--store-mode=open"), serveRootRefused),
		backend("no-store-mode", serveNative(without("store-mode")), serveLaunchInvalid),
		backend("other-store-mode", serveNative(without("store-mode"), "--store-mode=Open"), serveLaunchInvalid),
		backend("no-owner", serveNative(without("owner")), serveLaunchInvalid),
		backend("bad-owner", serveNative(without("owner"), "--owner=bad owner"), serveLaunchInvalid),
		backend("no-computer", serveNative(without("computer")), serveLaunchInvalid),
		backend("bad-computer", serveNative(without("computer"), "--computer=bad computer"), serveLaunchInvalid),
		backend("no-home", serveNative(without("home")), serveLaunchInvalid),
		backend("relative-home", serveNative(without("home"), "--home=home"), serveLaunchInvalid),
		backend("lifetime-pair", serveNative(nil, lifetime...), serveRootRefused),
		backend("host-lifetime-only", serveNative(nil, "--host-lifetime=host"), serveLaunchInvalid),
		backend("child-launch-only", serveNative(nil, "--child-launch=child"), serveLaunchInvalid),
		backend("bad-host-lifetime", serveNative(nil, "--host-lifetime=bad host", "--child-launch=child"), serveLaunchInvalid),
		backend("bad-child-launch", serveNative(nil, "--host-lifetime=host", "--child-launch=bad child"), serveLaunchInvalid),
		backend("mutations-without-lifetime", serveNative(nil, "--settings-mutations"), serveLaunchInvalid),
		backend("mutations", serveNative(nil, append([]string{"--settings-mutations"}, lifetime...)...), serveRootRefused),
		backend("drain-in-normal-mode", serveNative(nil, "--previous-host-drain-confirmed"), serveRootRefused),
	}
	for _, name := range []string{"profile-device", "profile-inode"} {
		rows = append(rows, silent("missing-"+name, serveNative(without(name))))
		for _, value := range []string{"", "0", "01", "+1", "-1", "0x1", "1 ", "a", "18446744073709551616"} {
			rows = append(rows, silent(name+"="+value, serveNative(without(name), "--"+name+"="+value)))
		}
	}
	for _, c := range rows {
		t.Run(c.name, func(t *testing.T) {
			var diagnostics bytes.Buffer
			code := boot.Run(c.args, applicationUntouched{}, applicationUntouched{}, &diagnostics)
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
	return fixture.Payload, serveNative([]string{"profile", "home"}, "--profile=fixture-profile", "--home=/Users/fixture",
		"--host-lifetime=fixture-host", "--child-launch=fixture-child", "--settings-mutations", "--shell-support-fd=3")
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
		// Accepted metadata reaches the backend, which refuses the absent root.
		{"accepted", args, payload, 1, serveRootRefused},
		{"accepted-hexadecimal-three", replaced("--shell-support-fd=3", "--shell-support-fd=0x3"), payload, 1, serveRootRefused},
		{"at-the-limit", args, padded(limit), 1, serveRootRefused},
		{"over-the-limit", args, padded(limit + 1), 2, serveShellInvalid},
		{"empty", args, nil, 2, serveShellInvalid},
		{"not-metadata", args, []byte("{}"), 2, serveShellInvalid},
		{"another-profile", replaced("--profile=fixture-profile", "--profile=p1"), payload, 2, serveShellInvalid},
		{"another-host-lifetime", replaced("--host-lifetime=fixture-host", "--host-lifetime=host"), payload, 2, serveShellInvalid},
		{"another-child", replaced("--child-launch=fixture-child", "--child-launch=child"), payload, 2, serveShellInvalid},
		{"without-mutations", replaced("--settings-mutations", "--settings-mutations=false"), payload, 2, serveShellInvalid},
		// Decoding refuses before the backend's own launch checks.
		{"metadata-before-backend-checks", replaced("--owner=owner", "--owner="), []byte("{}"), 2, serveShellInvalid},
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
		{"not-asked", with("--shell-support-fd=0"), 1, serveRootRefused},
		{"unknown-flag", with("--unknown"), 2, "flag provided but not defined: -unknown\nUsage of serve:\n  " + applicationServeFlags},
		{"startup-mode", with("--startup-mode=other"), 2, ""},
		{"codex-half", with("--codex-read-host=codex"), 2, serveCodexInvalid},
		{"fresh-with-drain", with("--startup-mode=fresh", "--previous-host-drain-confirmed"), 2, ""},
		{"device", with("--profile-device=01"), 2, ""},
		{"inode", with("--profile-inode=0"), 2, ""},
		{"rootless", with("--profile-root="), 2, ""},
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

// A real private profile shows what each launch flag selects: the store's owner
// and Computer, whether it is created or only opened, the host lifetime, the
// startup mode and the mutation storage.
func TestApplicationRunServesAPrivateProfile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("serve composes computer adapters that are macOS only")
	}
	for _, sequence := range serveSequences {
		t.Run(sequence.name, func(t *testing.T) {
			root := serveProfile(t)
			var stat syscall.Stat_t
			if err := syscall.Lstat(root, &stat); err != nil {
				t.Fatal(err)
			}
			for _, step := range sequence.steps {
				var before map[string]string
				if sequence.keeps && step.code != 0 {
					before = profileFiles(t, root)
				}
				args := append([]string{"serve", "--profile=p1", "--profile-root=" + root,
					fmt.Sprintf("--profile-device=%d", uint64(stat.Dev)), fmt.Sprintf("--profile-inode=%d", uint64(stat.Ino)),
					"--home=" + root}, strings.Fields(step.args)...)
				in, out := &applicationInput{}, &applicationOutput{}
				var diagnostics bytes.Buffer
				code := boot.Run(args, in, out, &diagnostics)
				if code != step.code || diagnostics.String() != step.diagnostics || out.Len() != 0 {
					t.Errorf("%s (%s): serve = %d, %q, %q; want %d, %q", step.name, step.args, code, out.String(), diagnostics.String(), step.code, step.diagnostics)
				}
				if before != nil {
					if after := profileFiles(t, root); !maps.Equal(before, after) {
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
	serveCreate         = "--owner=owner --computer=computer --store-mode=create "
	serveOpen           = "--owner=owner --computer=computer --store-mode=open "
)

var serveSequences = []struct {
	name string
	// keeps says that no refused step of the sequence changes a file.
	keeps bool
	steps []serveStep
}{
	{"binding and store mode", true, []serveStep{
		{"open before any store", serveOpen, 1, serveStoreRefused},
		{"first create", serveCreate, 0, ""},
		// The access store opens; the strict journal owner does not reopen.
		{"reopen", serveOpen, 1, serveJournalRefused},
		// The store is still what a create would publish, so the access store
		// takes it and the journal owner refuses as above.
		{"create over an untouched store", serveCreate, 1, serveJournalRefused},
		{"create over another owner's store", "--owner=other --computer=computer --store-mode=create", 1, serveStoreRefused},
		{"open by another owner", "--owner=other --computer=computer --store-mode=open", 1, serveStoreRefused},
		{"open by another computer", "--owner=owner --computer=other --store-mode=open", 1, serveStoreRefused},
	}},
	{"host lifetime", false, []serveStep{
		{"first create", serveCreate + "--host-lifetime=host-1 --child-launch=child-1", 0, ""},
		{"successor without a drain", serveOpen + "--host-lifetime=host-2 --child-launch=child-2", 1, serveHandoffRefused},
		{"successor with a drain confirmed", serveOpen + "--host-lifetime=host-3 --child-launch=child-3 --previous-host-drain-confirmed", 1, serveHandoffRefused},
		{"fresh session", serveOpen + "--host-lifetime=host-4 --child-launch=child-4 --startup-mode=fresh", 0, ""},
	}},
	// The fixture has no mutation storage directory. The start makes its stores
	// before it refuses.
	{"mutation storage", false, []serveStep{
		{"create with mutations", serveCreate + "--host-lifetime=host-1 --child-launch=child-1 --settings-mutations", 1, "farol backend: COMPUTER_MUTATION_STORE_UNAVAILABLE\n"},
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

// serveProfile creates a private profile root under the repository's
// _output/tmp, which the native profile policy accepts, unlike a world-writable
// system temp ancestor.
func serveProfile(t *testing.T) string {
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
	root, err := filepath.EvalSymlinks(created)
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// These inherited pipes and the directory are disposable; the effect is a mock.
func TestRetireLocalDownloadInheritedProtocol(t *testing.T) {
	const modeKey = "FAROL_TEST_RETIRE_CHILD"
	build, digest := strings.Repeat("a", 64), strings.Repeat("b", 64)
	name := "download-" + strings.Repeat("c", 32)
	if mode := os.Getenv(modeKey); mode != "" {
		calls := 0
		command := slotcommand.NewRetirement(slotcommand.Retirement{BuildID: build, Retire: func(_ context.Context, parent *os.File, gotName, gotDigest string) error {
			calls++
			actual, err := parent.Stat()
			expected, wantErr := os.Stat(os.Getenv("FAROL_TEST_RETIRE_DIR"))
			if err != nil || wantErr != nil || !os.SameFile(actual, expected) || gotName != name || gotDigest != digest {
				os.Exit(91)
			}
			if mode == "failure" {
				return errors.New("refused")
			}
			return nil
		}})
		code := command.Run([]string{"--build-id", build}, nil, os.Stdout, os.Stderr)
		if (mode == "success" || mode == "failure") != (calls == 1) {
			os.Exit(92)
		}
		os.Exit(code)
	}
	for _, row := range []struct {
		name, input string
		code        int
		output      string
	}{
		{"success", name + "\n" + digest, 0, "DOWNLOAD_RETIRED\n"},
		{"failure", name + "\n" + digest, 75, ""},
		{"missing separator", name + digest, 75, ""},
		{"trailing newline", name + "\n" + digest + "\n", 75, ""},
		{"uppercase digest", name + "\n" + strings.Repeat("B", 64), 75, ""},
		{"short digest", name + "\n" + digest[:63], 75, ""},
		{"bad name", "../" + name + "\n" + digest, 75, ""},
		{"uppercase name", "download-" + strings.Repeat("C", 32) + "\n" + digest, 75, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := t.TempDir()
			parent, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			if _, err := io.WriteString(write, row.input); err != nil {
				t.Fatal(err)
			}
			if err := write.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestRetireLocalDownloadInheritedProtocol$")
			cmd.Env = append(os.Environ(), modeKey+"="+row.name, "FAROL_TEST_RETIRE_DIR="+dir)
			cmd.ExtraFiles = []*os.File{read, parent}
			var out, diagnostics bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &diagnostics
			err = cmd.Run()
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			if code != row.code || out.String() != row.output || diagnostics.Len() != 0 {
				t.Fatalf("code=%d stdout=%q diagnostics=%q", code, out.String(), diagnostics.String())
			}
		})
	}
}

func TestSettleLocalDownloadRejectsInvalidFlagsBeforeDescriptors(t *testing.T) {
	build, ready := strings.Repeat("a", 64), strings.Repeat("d", 64)
	called := false
	command := slotcommand.NewSettlement(slotcommand.Settlement{BuildID: build, Settle: func(context.Context, *os.File, string, string, string) error { called = true; return nil }})
	for _, args := range [][]string{
		{"--build-id", build, "--ready-sha256", strings.Repeat("D", 64)},
		{"--build-id", build, "--ready-sha256", ready[:63]},
		{"--build-id", build, "--ready-sha256", ready, "extra"},
		{"--build-id", build, "--other", ready},
	} {
		var diagnostics bytes.Buffer
		if code := command.Run(args, nil, nil, &diagnostics); code != 2 || diagnostics.String() != "LOCAL_DOWNLOAD_SETTLEMENT_INPUT_INVALID\n" || called {
			t.Fatalf("args %q: code %d diagnostics %q called %v", args, code, diagnostics.String(), called)
		}
	}
}

// These inherited pipes and the directory are disposable; the effect is a mock.
func TestSettleLocalDownloadInheritedProtocol(t *testing.T) {
	const modeKey = "FAROL_TEST_SETTLE_CHILD"
	build, digest := strings.Repeat("a", 64), strings.Repeat("b", 64)
	name := "download-" + strings.Repeat("c", 32)
	if mode := os.Getenv(modeKey); mode != "" {
		calls := 0
		command := slotcommand.NewSettlement(slotcommand.Settlement{BuildID: build, Settle: func(_ context.Context, parent *os.File, gotName, gotDigest, readyDigest string) error {
			calls++
			actual, err := parent.Stat()
			expected, wantErr := os.Stat(os.Getenv("FAROL_TEST_SETTLE_DIR"))
			if err != nil || wantErr != nil || !os.SameFile(actual, expected) || gotName != name || gotDigest != digest || readyDigest != strings.Repeat("d", 64) {
				os.Exit(91)
			}
			if mode == "failure" {
				return errors.New("refused")
			}
			return nil
		}})
		code := command.Run([]string{"--build-id", build, "--ready-sha256", strings.Repeat("d", 64)}, nil, os.Stdout, os.Stderr)
		if (mode == "success" || mode == "failure") != (calls == 1) {
			os.Exit(92)
		}
		os.Exit(code)
	}
	for _, row := range []struct {
		name, input string
		code        int
		output      string
	}{
		{"success", name + "\n" + digest, 0, "DOWNLOAD_SETTLED\n"},
		{"failure", name + "\n" + digest, 75, ""},
		{"missing separator", name + digest, 75, ""},
		{"trailing newline", name + "\n" + digest + "\n", 75, ""},
		{"uppercase digest", name + "\n" + strings.Repeat("B", 64), 75, ""},
		{"short digest", name + "\n" + digest[:63], 75, ""},
		{"bad name", "../" + name + "\n" + digest, 75, ""},
		{"uppercase name", "download-" + strings.Repeat("C", 32) + "\n" + digest, 75, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := t.TempDir()
			parent, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			if _, err := io.WriteString(write, row.input); err != nil {
				t.Fatal(err)
			}
			if err := write.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestSettleLocalDownloadInheritedProtocol$")
			cmd.Env = append(os.Environ(), modeKey+"="+row.name, "FAROL_TEST_SETTLE_DIR="+dir)
			cmd.ExtraFiles = []*os.File{read, parent}
			var out, diagnostics bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &diagnostics
			err = cmd.Run()
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			if code != row.code || out.String() != row.output || diagnostics.Len() != 0 {
				t.Fatalf("code=%d stdout=%q diagnostics=%q", code, out.String(), diagnostics.String())
			}
		})
	}
}

// The inherited directory is disposable and publication is a mock.
func TestPublishLocalRecordInheritedProtocol(t *testing.T) {
	const modeKey = "FAROL_TEST_LOCAL_PUBLICATION_CHILD"
	build, digest, pending, previous := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	ready := "ready.json." + strings.Repeat("e", 24)
	pendingName := "download-pending.json." + strings.Repeat("f", 24)
	if mode := os.Getenv(modeKey); mode != "" {
		calls := 0
		command := slotcommand.NewLocalPublication(slotcommand.LocalPublication{BuildID: build, Publish: func(_ context.Context, parent *os.File, name, gotDigest, gotPending, gotPrevious string) error {
			calls++
			actual, err := parent.Stat()
			expected, wantErr := os.Stat(os.Getenv("FAROL_TEST_LOCAL_PUBLICATION_DIR"))
			wantName, wantPending, wantPrevious := ready, pending, previous
			if mode == "pending" {
				wantName, wantPending, wantPrevious = pendingName, "-", "-"
			}
			if mode == "ready first" {
				wantPrevious = "-"
			}
			if err != nil || wantErr != nil || !os.SameFile(actual, expected) || name != wantName || gotDigest != digest || gotPending != wantPending || gotPrevious != wantPrevious {
				os.Exit(91)
			}
			if mode == "failure" {
				return errors.New("refused")
			}
			return nil
		}})
		code := command.Run([]string{"--build-id", build}, nil, os.Stdout, os.Stderr)
		if (mode == "ready" || mode == "ready first" || mode == "pending" || mode == "failure") != (calls == 1) {
			os.Exit(92)
		}
		os.Exit(code)
	}
	for _, row := range []struct {
		name, input string
		code        int
		output      string
	}{
		{"ready", ready + "\n" + digest + "\n" + pending + "\n" + previous, 0, "LOCAL_RECORD_PUBLISHED\n"},
		{"ready first", ready + "\n" + digest + "\n" + pending + "\n-", 0, "LOCAL_RECORD_PUBLISHED\n"},
		{"pending", pendingName + "\n" + digest + "\n-\n-", 0, "LOCAL_RECORD_PUBLISHED\n"},
		{"failure", ready + "\n" + digest + "\n" + pending + "\n" + previous, 75, ""},
		{"trailing newline", ready + "\n" + digest + "\n" + pending + "\n-\n", 75, ""},
		{"missing field", ready + "\n" + digest + "\n" + pending, 75, ""},
		{"invalid digest", ready + "\n" + strings.Repeat("B", 64) + "\n" + pending + "\n-", 75, ""},
		{"missing pending", ready + "\n" + digest + "\n-\n-", 75, ""},
		{"invalid previous", ready + "\n" + digest + "\n" + pending + "\nwrong", 75, ""},
		{"pending with pending", pendingName + "\n" + digest + "\n" + pending + "\n-", 75, ""},
		{"pending with previous", pendingName + "\n" + digest + "\n-\n" + previous, 75, ""},
		{"wrong name", "../" + ready + "\n" + digest + "\n" + pending + "\n-", 75, ""},
		{"uppercase name", "ready.json." + strings.Repeat("E", 24) + "\n" + digest + "\n" + pending + "\n-", 75, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := t.TempDir()
			parent, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			if _, err := io.WriteString(write, row.input); err != nil {
				t.Fatal(err)
			}
			if err := write.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestPublishLocalRecordInheritedProtocol$")
			cmd.Env = append(os.Environ(), modeKey+"="+row.name, "FAROL_TEST_LOCAL_PUBLICATION_DIR="+dir)
			cmd.ExtraFiles = []*os.File{read, parent}
			var out, diagnostics bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &diagnostics
			err = cmd.Run()
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			if code != row.code || out.String() != row.output || diagnostics.Len() != 0 {
				t.Fatalf("code=%d stdout=%q diagnostics=%q", code, out.String(), diagnostics.String())
			}
		})
	}
}

// An incomplete transfer must fail before reading or acknowledging the request.
func TestOwnedReleaseHelperRefusesWithoutInstallationLease(t *testing.T) {
	for _, missing := range []string{"slot", "profile", "members", "aliased"} {
		t.Run(missing, func(t *testing.T) { refuseOwnedTransfer(t, missing) })
	}
}

func refuseOwnedTransfer(t *testing.T, missing string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var reads, writes []*os.File
	for range 4 {
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer read.Close()
		defer write.Close()
		reads, writes = append(reads, read), append(writes, write)
	}
	const request = "request must remain unread\n"
	if _, err := io.WriteString(writes[0], request); err != nil {
		t.Fatal(err)
	}
	if err := writes[0].Close(); err != nil {
		t.Fatal(err)
	}
	files := append([]*os.File(nil), reads...)
	files[1] = writes[1]
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestUpdaterHelperChildProcess$")
	child.Env = []string{"FAROL_TEST_UPDATER_HELPER_CHILD=" + ownedReleaseHelperCommand, "PATH=/farol-no-external-toolchain", "LANG=C.UTF-8"}
	files = append(files, ownedLifetimes(t)...)
	if missing != "slot" {
		slot, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer slot.Close()
		files = append(files, slot)
		switch missing {
		case "profile":
			files[4] = nil
		case "members":
			files[5] = nil
		case "aliased":
			files[5] = files[4]
		}
	}
	child.ExtraFiles = files
	child.WaitDelay = time.Second
	var out, diagnostics bytes.Buffer
	child.Stdout, child.Stderr = &out, &diagnostics
	err = child.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 79 || out.String() != `{"phase": "unknown", "error": "internal"}`+"\n" || diagnostics.Len() != 0 {
		t.Fatalf("child=%v output=%q diagnostics=%q", err, out.String(), diagnostics.String())
	}
	if rest, err := io.ReadAll(reads[0]); err != nil || string(rest) != request {
		t.Fatalf("request changed: %q, %v", rest, err)
	}
	if err := writes[1].Close(); err != nil {
		t.Fatal(err)
	}
	if ack, err := io.ReadAll(reads[1]); err != nil || len(ack) != 0 {
		t.Fatalf("unexpected ack: %q, %v", ack, err)
	}
}
