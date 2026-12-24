package launcher

import (
	"bytes"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"io"
	"os"
	"strings"
	"testing"
	"unsafe"
)

type launch struct {
	calls       int
	executable  string
	args        []string
	input       *os.File
	output      *os.File
	diagnostics io.Writer
	validate    func(client.DesktopLifetimeBinding, int, int64) bool
}

func (l *launch) run(code int) Launch {
	return func(executable string, args []string, input, output *os.File, diagnostics io.Writer, validate func(client.DesktopLifetimeBinding, int, int64) bool) int {
		l.calls++
		l.executable, l.args, l.input, l.output, l.diagnostics, l.validate = executable, args, input, output, diagnostics, validate
		return code
	}
}

func pipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { read.Close(); write.Close() })
	return read, write
}

func executable(path string, err error) func() (string, error) {
	return func() (string, error) { return path, err }
}

// binding is accepted by the production policy at desktop 100, now 1000.
func binding() client.DesktopLifetimeBinding {
	build := func(seed string) client.DesktopLifetimeBuild {
		digest := strings.Repeat(seed, 64)
		return client.DesktopLifetimeBuild{BuildID: digest, Digest: digest, Version: "1.2.3"}
	}
	return client.DesktopLifetimeBinding{
		Schema:      "farol.desktop-helper-lifetime/1",
		OperationID: "0123456789abcdef0123456789abcdef",
		Action:      "apply",
		Location:    "shared",
		Source:      build("a"),
		Target:      build("b"),
		Predecessor: client.DesktopLifetimeProcess{PID: 100, Start: "start"},
		Helper:      client.DesktopLifetimeProcess{PID: 200, Start: "start"},
		Deadline:    2000,
	}
}

func TestNewNamesTheCommand(t *testing.T) {
	command := New(Dependencies{Executable: executable("x", nil), Launch: (&launch{}).run(0)})
	if command.Name != "run-desktop-launcher" || Name != "run-desktop-launcher" || command.Run == nil {
		t.Fatalf("command = %q, entry set %v", command.Name, command.Run != nil)
	}
}

func TestRunHandsTheRealFilesAndArgumentsOnUnchanged(t *testing.T) {
	in, _ := pipe(t)
	_, out := pipe(t)
	args := []string{"first", "second"}
	var diagnostics bytes.Buffer
	spy := &launch{}
	command := New(Dependencies{Executable: executable("/path/farol-backend", nil), Launch: spy.run(0)})
	if code := command.Run(args, in, out, &diagnostics); code != 0 {
		t.Fatalf("code = %d", code)
	}
	if spy.calls != 1 {
		t.Fatalf("launch ran %d times", spy.calls)
	}
	if spy.executable != "/path/farol-backend" {
		t.Errorf("executable = %q", spy.executable)
	}
	if spy.input != in || spy.output != out {
		t.Errorf("streams are not the caller's files: %p %p, want %p %p", spy.input, spy.output, in, out)
	}
	if len(spy.args) != len(args) || unsafe.SliceData(spy.args) != unsafe.SliceData(args) {
		t.Errorf("arguments are not the caller's backing array")
	}
	if spy.diagnostics != io.Writer(&diagnostics) {
		t.Errorf("diagnostics writer is not the caller's")
	}
	if diagnostics.Len() != 0 {
		t.Errorf("adapter wrote %q", diagnostics.String())
	}
}

func TestRunHandsOnTheEmptyAndNilSuffix(t *testing.T) {
	in, _ := pipe(t)
	_, out := pipe(t)
	for name, args := range map[string][]string{"nil": nil, "empty": {}} {
		spy := &launch{}
		command := New(Dependencies{Executable: executable("x", nil), Launch: spy.run(0)})
		command.Run(args, in, out, io.Discard)
		if spy.calls != 1 || (spy.args == nil) != (args == nil) || len(spy.args) != 0 {
			t.Errorf("%s suffix arrived as %#v after %d calls", name, spy.args, spy.calls)
		}
	}
}

func TestRunPassesTheLifetimeBindingPolicy(t *testing.T) {
	in, _ := pipe(t)
	_, out := pipe(t)
	spy := &launch{}
	command := New(Dependencies{Executable: executable("x", nil), Launch: spy.run(0)})
	command.Run(nil, in, out, io.Discard)
	if spy.validate == nil {
		t.Fatal("no policy")
	}
	if !spy.validate(binding(), 100, 1000) {
		t.Error("policy refuses a valid binding")
	}
	for name, change := range map[string]func(*client.DesktopLifetimeBinding){
		"schema":   func(b *client.DesktopLifetimeBinding) { b.Schema = "other" },
		"expired":  func(b *client.DesktopLifetimeBinding) { b.Deadline = 1000 },
		"same pid": func(b *client.DesktopLifetimeBinding) { b.Helper.PID = 100 },
	} {
		b := binding()
		change(&b)
		if spy.validate(b, 100, 1000) {
			t.Errorf("policy accepts an invalid binding (%s)", name)
		}
	}
	if spy.validate(binding(), 101, 1000) {
		t.Error("policy accepts a binding of another desktop")
	}
}

func TestRunReturnsTheLaunchCodeUnchanged(t *testing.T) {
	in, _ := pipe(t)
	_, out := pipe(t)
	for _, want := range []int{0, 1, 70, 78, 79, 127, -1} {
		spy := &launch{}
		var diagnostics bytes.Buffer
		command := New(Dependencies{Executable: executable("x", nil), Launch: spy.run(want)})
		if got := command.Run(nil, in, out, &diagnostics); got != want || spy.calls != 1 || diagnostics.Len() != 0 {
			t.Errorf("code %d returned %d after %d calls, wrote %q", want, got, spy.calls, diagnostics.String())
		}
	}
}

func TestRunRefusesSilentlyWithoutCallingLaunch(t *testing.T) {
	in, _ := pipe(t)
	_, out := pipe(t)
	for name, c := range map[string]struct {
		executable func() (string, error)
		in         io.ReadCloser
		out        io.WriteCloser
	}{
		"executable unknown":             {executable("", errors.New("unknown")), in, out},
		"executable and wrapped streams": {executable("", errors.New("unknown")), io.NopCloser(in), nopWriteCloser{out}},
		"wrapped stdin":                  {executable("x", nil), io.NopCloser(in), out},
		"wrapped stdout":                 {executable("x", nil), in, nopWriteCloser{out}},
		"nil stdin":                      {executable("x", nil), nil, out},
		"nil stdout":                     {executable("x", nil), in, nil},
	} {
		spy := &launch{}
		var diagnostics bytes.Buffer
		command := New(Dependencies{Executable: c.executable, Launch: spy.run(0)})
		if code := command.Run([]string{"a"}, c.in, c.out, &diagnostics); code != 78 || spy.calls != 0 || diagnostics.Len() != 0 {
			t.Errorf("%s: code %d, %d launches, wrote %q; want 78, none, nothing", name, code, spy.calls, diagnostics.String())
		}
	}
}

// Every call asks for the executable afresh: the adapter keeps no state.
func TestRunAsksForTheExecutableOnEveryCall(t *testing.T) {
	in, _ := pipe(t)
	_, out := pipe(t)
	asked := 0
	spy := &launch{}
	command := New(Dependencies{Executable: func() (string, error) { asked++; return "x", nil }, Launch: spy.run(5)})
	for range 2 {
		if code := command.Run(nil, in, out, io.Discard); code != 5 {
			t.Fatalf("code = %d", code)
		}
	}
	if asked != 2 || spy.calls != 2 {
		t.Errorf("executable asked %d times, launch ran %d times", asked, spy.calls)
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
