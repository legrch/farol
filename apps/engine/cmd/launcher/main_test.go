package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const bundle = "FAROL_TEST_LAUNCHER_BUNDLE"

// The launcher replaces its process, so the test runs it in a child: this test
// program again, which then becomes the engine of the bundle named to it.
func TestMain(m *testing.M) {
	if path := os.Getenv(bundle); path != "" {
		os.Exit(become(func() (string, error) { return path, nil }, os.Args[1:], os.Environ()))
	}
	os.Exit(m.Run())
}

// child is a bundle with engine as its engine, and a launch of it.
func child(t *testing.T, engine string, mode os.FileMode, args ...string) *exec.Cmd {
	t.Helper()
	contents := filepath.Join(t.TempDir(), "Farol With Space.app", "Contents")
	app := filepath.Join(contents, "Resources", "app")
	if err := os.MkdirAll(app, 0o700); err != nil {
		t.Fatal(err)
	}
	if engine != "" {
		if err := os.WriteFile(filepath.Join(app, "farol-backend"), []byte(engine), mode); err != nil {
			t.Fatal(err)
		}
	}
	command := exec.Command(os.Args[0], args...)
	command.Env = []string{"KEPT=yes", packaged + "false", bundle + "=" + filepath.Join(contents, "MacOS", "Farol")}
	return command
}

func TestBecomesTheEngineOfItsBundle(t *testing.T) {
	const engine = `#!/bin/sh
printf '%s\n' "$$" "$0" "$KEPT" "$ELECTRON_FORCE_IS_PACKAGED" "$#" "$@"
exit 79
`
	command := child(t, engine, 0o700, "--one two", "", "--farol=a'b")
	output, err := command.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("exit = %v, want the engine's 79", err)
	}
	got := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	if len(got) != 9 || !strings.HasSuffix(got[1], "/Farol With Space.app/Contents/Resources/app/farol-backend") {
		t.Fatalf("engine saw %q", got)
	}
	want := []string{strconv.Itoa(command.Process.Pid), got[1], "yes", "true", "4", "run-desktop-launcher", "--one two", "", "--farol=a'b"}
	if !slices.Equal(got, want) {
		t.Fatalf("engine saw %q, want %q", got, want)
	}
}

func TestSaysThatItCouldNot(t *testing.T) {
	for name, tc := range map[string]struct {
		engine string
		mode   os.FileMode
		code   int
	}{
		"no engine":             {"", 0, 127},
		"engine not executable": {"#!/bin/sh\nexit 0\n", 0o600, 126},
	} {
		t.Run(name, func(t *testing.T) {
			command := child(t, tc.engine, tc.mode)
			var diagnostics strings.Builder
			command.Stderr = &diagnostics
			var exit *exec.ExitError
			if err := command.Run(); !errors.As(err, &exit) || exit.ExitCode() != tc.code {
				t.Fatalf("exit = %v, want %d", err, tc.code)
			}
			if !strings.HasPrefix(diagnostics.String(), "farol_launcher_failed: ") {
				t.Fatalf("said %q", diagnostics.String())
			}
		})
	}
}

func TestStopsWhenItsOwnPathIsUnknown(t *testing.T) {
	unknown := func() (string, error) { return "", errors.New("unknown") }
	if code := become(unknown, nil, nil); code != 126 {
		t.Fatalf("code = %d", code)
	}
}
