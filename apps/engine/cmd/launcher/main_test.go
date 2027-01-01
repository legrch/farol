package main

import (
	"bufio"
	"bytes"
	"debug/macho"
	"errors"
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
)

// The test binary doubles as the app executable in a disposable bundle.
// The shell stands in for Electron. No GUI or LaunchServices is involved.
func TestMain(m *testing.M) {
	if os.Getenv("FAROL_TEST_LAUNCHER") == "1" {
		main()
	}
	os.Exit(m.Run())
}

func child(t *testing.T, mode os.FileMode, desktop string, args ...string) *exec.Cmd {
	t.Helper()
	command := bundle(t, mode, desktop, args...)
	binary, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(command.Path, binary, 0o700); err != nil {
		t.Fatal(err)
	}
	return command
}

// Leave the executable slot empty so a production build gets its own fresh
// Mach-O file, even when the test runner uses a different signing identity.
func bundle(t *testing.T, mode os.FileMode, desktop string, args ...string) *exec.Cmd {
	t.Helper()
	contents := filepath.Join(t.TempDir(), "Farol With Space.app", "Contents")
	app := filepath.Join(contents, "Resources", "app")
	launcher := filepath.Join(contents, "MacOS", "Farol")
	electron := filepath.Join(contents, "Frameworks", "Electron Runtime.app", "Contents", "MacOS", "Electron")
	for _, dir := range []string{app, filepath.Dir(launcher), filepath.Dir(electron)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if mode != 0 {
		if err := os.WriteFile(filepath.Join(app, "farol-backend"), []byte("#!/bin/sh\nexit 99\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(electron, []byte("#!/bin/sh\n"+desktop), 0o700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(launcher, args...)
	command.Env = []string{"FAROL_TEST_LAUNCHER=1", "KEPT=yes", "ELECTRON_FORCE_IS_PACKAGED=false"}
	command.Stderr = os.Stderr
	return command
}

func TestDesktopArgumentsAndExit(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop supervision requires macOS")
	}
	const desktop = `printf '%s\n' "$PPID" "$KEPT" "$ELECTRON_FORCE_IS_PACKAGED" "$FAROL_DESKTOP_LIFETIME" "$FAROL_DESKTOP_LIFELINE" "$@"
exit 43
`
	command := child(t, 0o700, desktop, "--one two", "", "--farol=a'b")
	output, err := command.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 43 {
		t.Fatalf("exit = %v, want the desktop's 43", err)
	}
	got := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	app := filepath.Join(filepath.Dir(filepath.Dir(command.Path)), "Resources", "app")
	want := []string{strconv.Itoa(command.Process.Pid), "yes", "true", "1", "1", app, "--one two", "", "--farol=a'b"}
	if !slices.Equal(got, want) {
		t.Fatalf("desktop saw %q, want %q", got, want)
	}
}

func TestLauncherForwardsTermination(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop supervision requires macOS")
	}
	const desktop = `trap 'echo terminated; exit 42' TERM
echo ready
while :; do sleep 0.1; done
`
	command := child(t, 0o700, desktop)
	read := start(t, command)
	read("ready")
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	read("terminated")
	var exit *exec.ExitError
	if err := command.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 42 {
		t.Fatalf("exit = %v, want 42", err)
	}
}

func TestLauncherKeepsItsProgram(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop supervision requires macOS")
	}
	command := child(t, 0o700, "echo ready\nread -r line <&8\n")
	read := start(t, command)
	read("ready")
	program, err := exec.Command("/bin/ps", "-ww", "-p", strconv.Itoa(command.Process.Pid), "-o", "comm=").Output()
	if err != nil || strings.TrimSpace(string(program)) != command.Path {
		t.Errorf("launcher program = %q, want %q: %v", program, command.Path, err)
	}
}

func TestLauncherDeathClosesLifeline(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop supervision requires macOS")
	}
	// cat succeeds only at the end of a pipe that it could read.
	const desktop = `[ -p /dev/fd/8 ] || exit 1
echo ready
cat <&8 && echo eof
`
	command := child(t, 0o700, desktop)
	read := start(t, command)
	read("ready")
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	read("eof")
}

func start(t *testing.T, command *exec.Cmd) func(string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close() })
	defer writer.Close()
	command.Stdout = writer
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if command.ProcessState == nil {
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
			_ = command.Wait()
		}
	})
	if err := reader.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReader(reader)
	return func(want string) {
		t.Helper()
		got, err := lines.ReadString('\n')
		if err != nil || got != want+"\n" {
			t.Fatalf("desktop said %q, want %q: %v", got, want, err)
		}
	}
}

func TestInvalidBackendStopsBeforeDesktop(t *testing.T) {
	for name, tc := range map[string]struct {
		mode os.FileMode
		code int
	}{
		"missing":        {0, 127},
		"not executable": {0o600, 126},
	} {
		t.Run(name, func(t *testing.T) {
			command := child(t, tc.mode, "echo started\n")
			var diagnostics strings.Builder
			command.Stderr = &diagnostics
			var exit *exec.ExitError
			output, err := command.Output()
			if !errors.As(err, &exit) || exit.ExitCode() != tc.code || len(output) != 0 {
				t.Fatalf("exit = %v, want %d before desktop start, output %q", err, tc.code, output)
			}
			if !strings.HasPrefix(diagnostics.String(), "farol_launcher_failed: ") {
				t.Fatalf("said %q", diagnostics.String())
			}
		})
	}
}

// Build the production entry without installing a framework or starting a GUI.
func TestBuiltLauncherWithoutSparkle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("desktop supervision requires macOS")
	}
	command := bundle(t, 0700, "echo started\nexit 47\n")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", command.Path, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=1")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build launcher: %v: %s", err, output)
	}
	program, err := macho.Open(command.Path)
	if err != nil {
		t.Fatal(err)
	}
	libraries, err := program.ImportedLibraries()
	program.Close()
	if err != nil {
		t.Fatal(err)
	}
	cocoa := false
	for _, library := range libraries {
		if strings.Contains(library, "Sparkle") {
			t.Fatalf("links Sparkle at build time: %q", library)
		}
		cocoa = cocoa || strings.Contains(library, "/Cocoa.framework/")
	}
	if !cocoa {
		t.Fatalf("missing Cocoa in %v", libraries)
	}
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	output, err := command.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 47 || string(output) != "started\n" || strings.Contains(diagnostics.String(), "desktop_launcher_update") {
		t.Fatalf("exit %v, output %q, diagnostics %q", err, output, diagnostics.String())
	}
}
