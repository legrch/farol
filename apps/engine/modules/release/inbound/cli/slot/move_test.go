package slot

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPlacementRejectsBeforeDescriptorUse(t *testing.T) {
	build := strings.Repeat("a", 64)
	digest := strings.Repeat("b", 64)
	calls := 0
	place := func(context.Context, *os.File, string, string, []byte) error { calls++; return nil }
	for name, row := range map[string]struct {
		deps Placement
		args []string
	}{
		"missing args":    {Placement{BuildID: build, Place: place}, nil},
		"extra arg":       {Placement{BuildID: build, Place: place}, []string{"--build-id", build, "--ready-sha256", digest, "extra"}},
		"wrong flags":     {Placement{BuildID: build, Place: place}, []string{"--other", build, "--ready-sha256", digest}},
		"different build": {Placement{BuildID: build, Place: place}, []string{"--build-id", strings.Repeat("c", 64), "--ready-sha256", digest}},
		"invalid build":   {Placement{BuildID: "development", Place: place}, []string{"--build-id", "development", "--ready-sha256", digest}},
		"invalid digest":  {Placement{BuildID: build, Place: place}, []string{"--build-id", build, "--ready-sha256", strings.Repeat("B", 64)}},
		"short digest":    {Placement{BuildID: build, Place: place}, []string{"--build-id", build, "--ready-sha256", digest[:63]}},
		"nil place":       {Placement{BuildID: build}, []string{"--build-id", build, "--ready-sha256", digest}},
	} {
		t.Run(name, func(t *testing.T) {
			var flags [2]int
			var errs [2]error
			for i, fd := range []uintptr{inputDescriptor, directoryDescriptor} {
				flags[i], errs[i] = unix.FcntlInt(fd, unix.F_GETFD, 0)
			}
			command := NewPlacement(row.deps)
			if command.Name != "place-verified-update" {
				t.Fatalf("name %q", command.Name)
			}
			if code := command.Run(row.args, nil, nil, io.Discard); code != 2 {
				t.Fatalf("code %d", code)
			}
			if calls != 0 {
				t.Fatal("called Place")
			}
			for i, fd := range []uintptr{inputDescriptor, directoryDescriptor} {
				after, err := unix.FcntlInt(fd, unix.F_GETFD, 0)
				if after != flags[i] || err != errs[i] {
					t.Fatalf("fd %d changed: %d %v -> %d %v", fd, flags[i], errs[i], after, err)
				}
			}
		})
	}
}

// This uses only disposable pipes and directories; it does not exercise a native placement.
func TestPlacementInheritedDescriptors(t *testing.T) {
	const modeKey = "FAROL_TEST_PLACEMENT_CHILD"
	build, digest := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if mode := os.Getenv(modeKey); mode != "" {
		called := false
		command := NewPlacement(Placement{BuildID: build, Place: func(_ context.Context, directory *os.File, name, gotDigest string, binding []byte) error {
			called = true
			actual, err := directory.Stat()
			expected, wantErr := os.Stat(os.Getenv("FAROL_TEST_PLACEMENT_DIR"))
			if err != nil || wantErr != nil || !os.SameFile(actual, expected) || name != "extract" || gotDigest != digest || string(binding) != "binding" {
				os.Exit(91)
			}
			if mode == "failure" {
				return errors.New("refused")
			}
			return nil
		}})
		code := command.Run([]string{"--build-id", build, "--ready-sha256", digest}, nil, os.Stdout, os.Stderr)
		if called != (mode != "missing") {
			os.Exit(92)
		}
		os.Exit(code)
	}
	for _, mode := range []string{"success", "missing", "failure"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			directory, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer directory.Close()
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			data := "extract\nbinding"
			if mode == "missing" {
				data = "extract"
			}
			if _, err := io.WriteString(write, data); err != nil {
				t.Fatal(err)
			}
			if err := write.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestPlacementInheritedDescriptors$")
			cmd.Env = append(os.Environ(), modeKey+"="+mode, "FAROL_TEST_PLACEMENT_DIR="+dir)
			cmd.ExtraFiles = []*os.File{read, directory}
			var out, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &stderr
			err = cmd.Run()
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			wantCode, wantOutput := 75, ""
			if mode == "success" {
				wantCode, wantOutput = 0, "UPDATE_PLACED\n"
			}
			if code != wantCode || out.String() != wantOutput || stderr.Len() != 0 {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), stderr.String())
			}
		})
	}
}

func TestInterruptedRetirementRejectsArguments(t *testing.T) {
	build := strings.Repeat("a", 64)
	calls := 0
	retire := func(context.Context, *os.File, string, string) error { calls++; return nil }
	for _, args := range [][]string{nil, {"--build-id", "other"}, {"--other", build}, {"--build-id", build, "extra"}} {
		var diagnostics bytes.Buffer
		c := NewInterruptedRetirement(InterruptedRetirement{BuildID: build, Retire: retire})
		if c.Name != "retire-interrupted-download" || c.Run(args, nil, nil, &diagnostics) != 2 || diagnostics.String() != "INTERRUPTED_DOWNLOAD_INPUT_INVALID\n" || calls != 0 {
			t.Fatal("invalid arguments accepted")
		}
	}
}

// The child receives disposable descriptors; this does not exercise a native retirement.
func TestInterruptedRetirementInheritedDescriptors(t *testing.T) {
	const modeKey = "FAROL_TEST_INTERRUPTED_CHILD"
	build, pending, receipt := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	if mode := os.Getenv(modeKey); mode != "" {
		called := false
		c := NewInterruptedRetirement(InterruptedRetirement{BuildID: build, Retire: func(_ context.Context, parent *os.File, p, r string) error {
			called = true
			actual, err := parent.Stat()
			expected, wantErr := os.Stat(os.Getenv("FAROL_TEST_INTERRUPTED_DIR"))
			if err != nil || wantErr != nil || !os.SameFile(actual, expected) || p != pending || r != receipt {
				os.Exit(91)
			}
			if mode == "failure" {
				return errors.New("refused")
			}
			return nil
		}})
		code := c.Run([]string{"--build-id", build}, nil, os.Stdout, os.Stderr)
		if called != (mode == "success" || mode == "failure") {
			os.Exit(92)
		}
		os.Exit(code)
	}
	for _, mode := range []string{"success", "failure", "trailing", "missing", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			directory, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer directory.Close()
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			data := pending + "\n" + receipt
			switch mode {
			case "trailing":
				data += "\n"
			case "missing":
				data = pending
			case "invalid":
				data = pending + "\n" + strings.Repeat("C", 64)
			}
			if _, err := io.WriteString(write, data); err != nil {
				t.Fatal(err)
			}
			if err := write.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestInterruptedRetirementInheritedDescriptors$")
			cmd.Env = append(os.Environ(), modeKey+"="+mode, "FAROL_TEST_INTERRUPTED_DIR="+dir)
			cmd.ExtraFiles = []*os.File{read, directory}
			var out, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &stderr
			err = cmd.Run()
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			wantCode, wantOutput := 75, ""
			if mode == "success" {
				wantCode, wantOutput = 0, "INTERRUPTED_DOWNLOAD_RETIRED\n"
			}
			if code != wantCode || out.String() != wantOutput || stderr.Len() != 0 {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), stderr.String())
			}
		})
	}
}
