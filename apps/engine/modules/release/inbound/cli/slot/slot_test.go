package slot

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/install"
	slotnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
	"golang.org/x/sys/unix"
)

// These tests carry over the behavior of the former boot implementation,
// boot/installedslotbinding.go, which this adapter replaced.

const fixturePath = "../../../infra/native/slot/testdata/slot-binding.bytes"

// native is the composition boot builds: the real Release publisher.
func native(build string) Dependencies[*slotnative.Publisher] {
	return Dependencies[*slotnative.Publisher]{BuildID: build, Open: slotnative.New}
}

// Real Release service/native publisher and disposable descriptors. This does
// not launch an app/helper, transfer native admission or prove macOS semantics.
func TestInheritedInstalledSlotBinding(t *testing.T) {
	fixture, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"confirmed", "existing", "mismatch", "invalid", "oversized", "deadline", "wrong-directory", "lost-ack"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			data := append([]byte(nil), fixture...)
			filename := filepath.Join(root, "slot-binding.json")
			if mode == "existing" || mode == "mismatch" {
				if err := os.WriteFile(filename, fixture, 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "mismatch":
				data = bytes.Replace(data, []byte(`"shared"`), []byte(`"legacy"`), 1)
			case "invalid":
				data = []byte("{}\n")
			case "oversized":
				data = bytes.Repeat([]byte("x"), 8193)
			}
			directory, err := os.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer directory.Close()
			if mode == "wrong-directory" {
				if err := os.WriteFile(filepath.Join(root, "not-directory"), []byte("file"), 0600); err != nil {
					t.Fatal(err)
				}
				directory.Close()
				directory, err = os.Open(filepath.Join(root, "not-directory"))
				if err != nil {
					t.Fatal(err)
				}
				defer directory.Close()
			}
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			defer write.Close()
			inputFD, err := unix.Dup(int(read.Fd()))
			if err != nil {
				t.Fatal(err)
			}
			directoryFD, err := unix.Dup(int(directory.Fd()))
			if err != nil {
				unix.Close(inputFD)
				t.Fatal(err)
			}
			deadline := time.Now().Add(2 * time.Second)
			var written chan struct{}
			if mode == "deadline" {
				deadline = time.Now().Add(10 * time.Millisecond)
			} else {
				written = make(chan struct{})
				go func() {
					defer close(written)
					_, _ = write.Write(data)
					_ = write.Close()
				}()
			}
			var output, diagnostics bytes.Buffer
			var out io.Writer = &output
			if mode == "lost-ack" {
				out = slotBindingFailedWriter{}
			}
			code := publish(native(strings.Repeat("a", 64)), []string{"--build-id", strings.Repeat("a", 64)}, inputFD, directoryFD, deadline, out, &diagnostics)
			if written != nil {
				<-written
			}
			wanted := 70
			if mode == "confirmed" || mode == "existing" {
				wanted = 0
			} else if mode == "lost-ack" {
				wanted = 75
			}
			if code != wanted || (wanted == 0 && (output.String() != "SLOT_BINDING_OK\n" || diagnostics.Len() != 0)) || (wanted != 0 && output.Len() != 0) {
				t.Fatalf("code=%d output=%q diagnostic=%q", code, output.String(), diagnostics.String())
			}
			if (wanted == 70 && diagnostics.String() != slotBindingDiagnostic) || (mode == "lost-ack" && diagnostics.Len() != 0) {
				t.Fatalf("diagnostic=%q", diagnostics.String())
			}
			var stat unix.Stat_t
			if unix.Fstat(inputFD, &stat) != unix.EBADF || unix.Fstat(directoryFD, &stat) != unix.EBADF {
				t.Fatal("child-owned descriptor leaked")
			}
			if _, err := directory.Stat(); err != nil {
				t.Fatal("parent's borrowed descriptor was closed", err)
			}
			actual, err := os.ReadFile(filename)
			if wanted == 0 || mode == "lost-ack" || mode == "mismatch" {
				if err != nil || !bytes.Equal(actual, fixture) {
					t.Fatal("committed or immutable bytes changed", err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatal("refused input published bytes", err)
			}
		})
	}
}

const slotBindingDiagnostic = "installed slot binding refused or unconfirmed\n"

type slotBindingShortWriter struct{ written bytes.Buffer }

func (w *slotBindingShortWriter) Write(p []byte) (int, error) { return w.written.Write(p[:len(p)-1]) }

// inheritedSlotBindingInput returns a child-owned descriptor of a pipe that
// already holds data and has no writer left.
func inheritedSlotBindingInput(t *testing.T, data []byte) int {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	if _, err := write.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Dup(int(read.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

// A descriptor that cannot become a file is 70 with no diagnostic line, and the
// input is still closed. A directory descriptor that cannot be closed is 75,
// whatever the publication decided. A short acknowledgement is 75.
func TestInstalledSlotBindingDescriptorAndAcknowledgementFailures(t *testing.T) {
	fixture, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	build := strings.Repeat("a", 64)
	args := []string{"--build-id", build}
	var stat unix.Stat_t

	inputFD := inheritedSlotBindingInput(t, fixture)
	var out, diagnostics bytes.Buffer
	code := publish(native(build), args, inputFD, -1, time.Now().Add(2*time.Second), &out, &diagnostics)
	if code != 70 || out.Len() != 0 || diagnostics.Len() != 0 || unix.Fstat(inputFD, &stat) != unix.EBADF {
		t.Fatalf("no directory: code=%d output=%q diagnostic=%q", code, out.String(), diagnostics.String())
	}

	inputFD = inheritedSlotBindingInput(t, fixture)
	code = publish(native(build), args, inputFD, 1<<20, time.Now().Add(2*time.Second), &out, &diagnostics)
	if code != 75 || out.Len() != 0 || diagnostics.String() != slotBindingDiagnostic || unix.Fstat(inputFD, &stat) != unix.EBADF {
		t.Fatalf("closed directory: code=%d output=%q diagnostic=%q", code, out.String(), diagnostics.String())
	}

	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	directory, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	directoryFD, err := unix.Dup(int(directory.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	diagnostics.Reset()
	short := &slotBindingShortWriter{}
	code = publish(native(build), args, inheritedSlotBindingInput(t, fixture), directoryFD, time.Now().Add(2*time.Second), short, &diagnostics)
	if code != 75 || diagnostics.Len() != 0 || short.written.String() != "SLOT_BINDING_OK" {
		t.Fatalf("short acknowledgement: code=%d output=%q diagnostic=%q", code, short.written.String(), diagnostics.String())
	}
}

// A build identity that matches but is not 64 lowercase hex digits is refused.
func TestInstalledSlotBindingRejectsMalformedBuildIdentity(t *testing.T) {
	for _, build := range []string{"development", strings.Repeat("a", 63), strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		if code := publish(native(build), []string{"--build-id", build}, -1, -1, time.Now(), io.Discard, io.Discard); code != 2 {
			t.Fatal("malformed build accepted", build, code)
		}
	}
}

type slotBindingFailedWriter struct{}

func (slotBindingFailedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestInstalledSlotBindingRejectsCrossedBuildBeforeFDUse(t *testing.T) {
	for _, args := range [][]string{nil, {"--build-id", "other"}, {"--build-id", strings.Repeat("a", 64), "extra"}} {
		if code := publish(native(strings.Repeat("a", 64)), args, -1, -1, time.Now(), io.Discard, io.Discard); code != 2 {
			t.Fatal("invalid build selection accepted", args, code)
		}
	}
}

type answer struct {
	result   install.SlotBindingResult
	err      error
	bytes    []byte
	deadline time.Time
	publish  func()
}

func (a *answer) Publish(ctx context.Context, data []byte) (install.SlotBindingResult, error) {
	a.bytes = data
	a.deadline, _ = ctx.Deadline()
	if a.publish != nil {
		a.publish()
	}
	return a.result, a.err
}

func held(t *testing.T) int {
	t.Helper()
	directory, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	fd, err := unix.Dup(int(directory.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

// Only a confirmed SLOT_BINDING_OK is 0; an unknown or failed publication is
// 75; every other decision is 70. The publisher sees the exact input bytes
// under the command's own deadline, after the input is consumed and while the
// borrowed directory is still open.
func TestPublishMapsThePublicationDecision(t *testing.T) {
	build := strings.Repeat("a", 64)
	for name, c := range map[string]struct {
		result install.SlotBindingResult
		err    error
		open   error
		code   int
	}{
		"confirmed":    {result: install.SlotBindingResult{Decision: install.SlotBindingConfirmed, Code: "SLOT_BINDING_OK"}},
		"other-code":   {result: install.SlotBindingResult{Decision: install.SlotBindingConfirmed, Code: "other"}, code: 70},
		"refused":      {result: install.SlotBindingResult{Decision: install.SlotBindingRefused, Code: "slot_binding_mismatch"}, code: 70},
		"unknown":      {result: install.SlotBindingResult{Decision: install.SlotBindingUnknown}, code: 75},
		"unclassified": {code: 75},
		"error":        {result: install.SlotBindingResult{Decision: install.SlotBindingRefused}, err: errors.New("native"), code: 75},
		"unopened":     {open: errors.New("directory"), code: 70},
	} {
		t.Run(name, func(t *testing.T) {
			inputFD, directoryFD := inheritedSlotBindingInput(t, []byte("binding")), held(t)
			var stat unix.Stat_t
			publisher := &answer{result: c.result, err: c.err, publish: func() {
				if unix.Fstat(inputFD, &stat) != unix.EBADF || unix.Fstat(directoryFD, &stat) != nil {
					t.Error("descriptor order")
				}
			}}
			dependencies := Dependencies[*answer]{BuildID: build, Open: func(directory *os.File) (*answer, error) {
				flags, err := unix.FcntlInt(directory.Fd(), unix.F_GETFD, 0)
				if int(directory.Fd()) != directoryFD || err != nil || flags&unix.FD_CLOEXEC == 0 {
					t.Error("directory handle")
				}
				if c.open != nil {
					return nil, c.open
				}
				return publisher, nil
			}}
			deadline := time.Now().Add(time.Minute)
			var out, diagnostics bytes.Buffer
			code := publish(dependencies, []string{"--build-id", build}, inputFD, directoryFD, deadline, &out, &diagnostics)
			wantOut, wantDiagnostics := "", slotBindingDiagnostic
			if c.code == 0 {
				wantOut, wantDiagnostics = "SLOT_BINDING_OK\n", ""
			}
			if code != c.code || out.String() != wantOut || diagnostics.String() != wantDiagnostics || unix.Fstat(directoryFD, &stat) != unix.EBADF {
				t.Fatalf("code=%d output=%q diagnostic=%q", code, out.String(), diagnostics.String())
			}
			if c.open == nil && (string(publisher.bytes) != "binding" || !publisher.deadline.Equal(deadline)) {
				t.Fatalf("bytes=%q deadline=%v", publisher.bytes, publisher.deadline)
			}
		})
	}
}

// The command names its arguments, reads descriptor 3, holds descriptor 4 and
// gives the whole attempt three seconds from its own start. The whole-command
// witnesses over real inherited descriptors are in tests/integration/command.
func TestNewNamesTheCommandAndItsInheritedProtocol(t *testing.T) {
	command := New(native("development"))
	if command.Name != "publish-installed-slot-binding" || command.Run == nil {
		t.Fatalf("command = %q", command.Name)
	}
	if inputDescriptor != 3 || directoryDescriptor != 4 || budget != 3*time.Second || maximum != 8192 {
		t.Fatal("inherited protocol changed")
	}
	if code := command.Run([]string{"--build-id", "development"}, nil, nil, io.Discard); code != 2 {
		t.Fatal("malformed build accepted", code)
	}
}
