package command

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

type recorded struct {
	calls       int
	args        []string
	in          io.ReadCloser
	out         io.WriteCloser
	diagnostics io.Writer
}

func (r *recorded) command(name string, code int) Command {
	return Command{Name: name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		r.calls++
		r.args, r.in, r.out, r.diagnostics = args, in, out, diagnostics
		return code
	}}
}

// opaque has a dynamic type no wrapper could preserve by accident.
type opaque struct{ closes *int }

func (opaque) Read([]byte) (int, error)    { return 0, io.EOF }
func (opaque) Write(p []byte) (int, error) { return len(p), nil }
func (o opaque) Close() error              { *o.closes++; return nil }

func table(t *testing.T, commands ...Command) Table {
	t.Helper()
	built, err := NewTable(commands...)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func TestDispatchMatchesOnlyTheExactFirstArgument(t *testing.T) {
	var serve, launch recorded
	commands := table(t, serve.command("serve", 0), launch.command("run-desktop-launcher", 78))
	for _, args := range [][]string{
		{"serve2"},
		{"serv"},
		{"se"},
		{"serve "},
		{" serve"},
		{"serve\n"},
		{"SERVE"},
		{"Serve"},
		{"-serve"},
		{"--serve"},
		{""},
		{"run-desktop-launcher2"},
		{"RUN-DESKTOP-LAUNCHER"},
		{"unknown", "serve"},
		{"unknown", "run-desktop-launcher"},
	} {
		if code, matched := commands.Dispatch(args, nil, nil, nil); code != 0 || matched {
			t.Errorf("Dispatch(%q) = %d, %t; want 0, false", args, code, matched)
		}
	}
	if serve.calls != 0 || launch.calls != 0 {
		t.Fatalf("a near-match ran a command: serve %d, launcher %d", serve.calls, launch.calls)
	}
	if code, matched := commands.Dispatch([]string{"serve"}, nil, nil, nil); code != 0 || !matched || serve.calls != 1 || launch.calls != 0 {
		t.Fatalf("exact match = %d, %t, serve %d, launcher %d", code, matched, serve.calls, launch.calls)
	}
	if code, matched := commands.Dispatch([]string{"run-desktop-launcher"}, nil, nil, nil); code != 78 || !matched || serve.calls != 1 || launch.calls != 1 {
		t.Fatalf("second command = %d, %t, serve %d, launcher %d", code, matched, serve.calls, launch.calls)
	}
}

func TestDispatchWithoutArgumentsMatchesNothing(t *testing.T) {
	var probe recorded
	commands := table(t, probe.command("serve", 0))
	for name, args := range map[string][]string{"nil": nil, "empty": {}} {
		if code, matched := commands.Dispatch(args, nil, nil, nil); code != 0 || matched {
			t.Errorf("%s args = %d, %t; want 0, false", name, code, matched)
		}
	}
	if probe.calls != 0 {
		t.Fatal("a command ran without arguments")
	}
}

func TestTheZeroTableMatchesNothing(t *testing.T) {
	if code, matched := (Table{}).Dispatch([]string{"serve"}, nil, nil, nil); code != 0 || matched {
		t.Fatalf("zero table = %d, %t; want 0, false", code, matched)
	}
	empty := table(t)
	if code, matched := empty.Dispatch([]string{"serve"}, nil, nil, nil); code != 0 || matched {
		t.Fatalf("empty table = %d, %t; want 0, false", code, matched)
	}
}

func TestDispatchHandsOnTheSuffixItself(t *testing.T) {
	var got recorded
	commands := table(t, got.command("go", 0))
	args := []string{"go", "--profile", "p1", "", "tail"}
	original := slices.Clone(args)
	if _, matched := commands.Dispatch(args, nil, nil, nil); !matched {
		t.Fatal("no match")
	}
	if !slices.Equal(got.args, original[1:]) || !slices.Equal(args, original) {
		t.Fatalf("suffix %q, args %q; want %q, %q", got.args, args, original[1:], original)
	}
	if len(got.args) != 4 || &got.args[0] != &args[1] {
		t.Fatal("the suffix is not args[1:] itself")
	}
	// The suffix is handed on untouched even when it is empty.
	if _, matched := commands.Dispatch([]string{"go"}, nil, nil, nil); !matched || len(got.args) != 0 {
		t.Fatalf("empty suffix = %q, matched %t", got.args, matched)
	}
}

func TestDispatchPassesTheStreamValuesThroughIdentically(t *testing.T) {
	var got recorded
	commands := table(t, got.command("go", 0))

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	diagnostics := &struct{ io.Writer }{io.Discard}
	if _, matched := commands.Dispatch([]string{"go"}, read, write, diagnostics); !matched {
		t.Fatal("no match")
	}
	// An *os.File stays the same *os.File: nothing wraps it.
	if in, ok := got.in.(*os.File); !ok || in != read || got.in != io.ReadCloser(read) {
		t.Fatalf("stdin %T is not the caller's *os.File", got.in)
	}
	if out, ok := got.out.(*os.File); !ok || out != write || got.out != io.WriteCloser(write) {
		t.Fatalf("stdout %T is not the caller's *os.File", got.out)
	}
	if got.diagnostics != io.Writer(diagnostics) {
		t.Fatalf("diagnostics %T is not the caller's writer", got.diagnostics)
	}

	closes := 0
	stream := opaque{closes: &closes}
	if _, matched := commands.Dispatch([]string{"go"}, stream, stream, io.Discard); !matched {
		t.Fatal("no match")
	}
	if got.in != io.ReadCloser(stream) || got.out != io.WriteCloser(stream) || got.diagnostics != io.Writer(io.Discard) {
		t.Fatalf("custom streams changed: %T %T %T", got.in, got.out, got.diagnostics)
	}
	if closes != 0 {
		t.Fatalf("the table closed a caller stream %d times", closes)
	}

	// Nil streams stay nil.
	if _, matched := commands.Dispatch([]string{"go"}, nil, nil, nil); !matched || got.in != nil || got.out != nil || got.diagnostics != nil {
		t.Fatalf("nil streams became %v %v %v", got.in, got.out, got.diagnostics)
	}
}

func TestDispatchReturnsTheExitCodeUnchanged(t *testing.T) {
	for _, code := range []int{0, 1, 2, 70, 75, 78, 79, 127, -1} {
		var got recorded
		commands := table(t, got.command("go", code))
		if result, matched := commands.Dispatch([]string{"go"}, nil, nil, nil); result != code || !matched || got.calls != 1 {
			t.Errorf("code %d came back as %d, matched %t, calls %d", code, result, matched, got.calls)
		}
	}
}

func TestDispatchRunsExactlyOneCommandOnce(t *testing.T) {
	var first, second, third recorded
	commands := table(t, first.command("a", 1), second.command("b", 2), third.command("c", 3))
	if code, matched := commands.Dispatch([]string{"b", "x"}, nil, nil, nil); code != 2 || !matched {
		t.Fatalf("got %d, %t", code, matched)
	}
	if first.calls != 0 || second.calls != 1 || third.calls != 0 {
		t.Fatalf("calls %d %d %d; want 0 1 0", first.calls, second.calls, third.calls)
	}
}

func TestRunAnswersAnUnownedArgumentWithTheUsageLine(t *testing.T) {
	var got recorded
	commands := table(t, got.command("go", 7))
	var diagnostics bytes.Buffer
	closes := 0
	out := opaque{&closes}
	if code := commands.Run([]string{"go", "x"}, nil, out, &diagnostics, "usage: line"); code != 7 || got.calls != 1 || got.out != out || diagnostics.Len() != 0 {
		t.Fatal("owned argument", code, got.calls, diagnostics.String())
	}
	for _, args := range [][]string{nil, {"stop"}} {
		diagnostics.Reset()
		if code := commands.Run(args, nil, nil, &diagnostics, "usage: line"); code != 2 || diagnostics.String() != "usage: line\n" {
			t.Fatal("unowned argument", args, code, diagnostics.String())
		}
	}
	if got.calls != 1 {
		t.Fatal("a command ran for an unowned argument")
	}
}

func TestNewTableRefusesInvalidCommands(t *testing.T) {
	var probe recorded
	for name, commands := range map[string][]Command{
		"empty name":          {probe.command("", 0)},
		"empty after valid":   {probe.command("serve", 0), probe.command("", 0)},
		"duplicate":           {probe.command("serve", 0), probe.command("serve", 1)},
		"duplicate not first": {probe.command("a", 0), probe.command("b", 0), probe.command("c", 0), probe.command("b", 0)},
		"no entry":            {{Name: "serve"}},
	} {
		built, err := NewTable(commands...)
		if !errors.Is(err, ErrTable) || err == nil {
			t.Errorf("%s: err = %v; want ErrTable", name, err)
		}
		if code, matched := built.Dispatch([]string{"serve"}, nil, nil, nil); code != 0 || matched {
			t.Errorf("%s: the refused table still matches", name)
		}
	}
	if probe.calls != 0 {
		t.Fatal("construction ran a command")
	}
}

func TestTableIgnoresLaterEditsOfTheSourceSlice(t *testing.T) {
	var a, b recorded
	commands := []Command{a.command("a", 1), b.command("b", 2)}
	built := table(t, commands...)
	commands[0] = b.command("a", 99)
	commands[1].Name = "z"
	if code, matched := built.Dispatch([]string{"a"}, nil, nil, nil); code != 1 || !matched {
		t.Fatalf("an edit of the source slice reached the table: %d, %t", code, matched)
	}
	if code, matched := built.Dispatch([]string{"b"}, nil, nil, nil); code != 2 || !matched {
		t.Fatalf("a rename of the source slice reached the table: %d, %t", code, matched)
	}
	if _, matched := built.Dispatch([]string{"z"}, nil, nil, nil); matched {
		t.Fatal("a renamed source entry matched")
	}
}

// graph stands for the dependencies one role builds.
type graph struct{ role string }

// constructor is a module's command constructor: it names its command and only
// captures its dependencies.
func constructor(name string, ran *[]string) func(*graph) Command {
	return func(dependencies *graph) Command {
		return Command{Name: name, Run: func(args []string, _ io.ReadCloser, _ io.WriteCloser, _ io.Writer) int {
			*ran = append(*ran, name+":"+dependencies.role+":"+strings.Join(args, " "))
			return len(args)
		}}
	}
}

func TestDeferBuildsNoGraphUntilItsCommandRuns(t *testing.T) {
	var built, ran []string
	root := func(role string) func() *graph {
		return func() *graph {
			built = append(built, role)
			return &graph{role}
		}
	}
	commands := table(t,
		Defer(constructor("first", &ran), root("one")),
		Defer(constructor("second", &ran), root("two")),
		Defer(constructor("third", &ran), root("three")),
	)
	if len(built) != 0 || len(ran) != 0 {
		t.Fatalf("building the table built %q and ran %q", built, ran)
	}
	for _, args := range [][]string{nil, {"unknown"}} {
		if _, matched := commands.Dispatch(args, nil, nil, nil); matched || len(built) != 0 {
			t.Fatalf("an unowned argument built %q", built)
		}
	}
	code, matched := commands.Dispatch([]string{"second", "a", "b"}, nil, nil, nil)
	if code != 2 || !matched || !slices.Equal(built, []string{"two"}) || !slices.Equal(ran, []string{"second:two:a b"}) {
		t.Fatalf("code %d, matched %t, built %q, ran %q", code, matched, built, ran)
	}
}

func TestDeferKeepsTheConstructorsNameAndPassesTheStreams(t *testing.T) {
	var got recorded
	closes := 0
	stream := opaque{closes: &closes}
	command := Defer(func(struct{}) Command { return got.command("owned", 9) }, func() struct{} { return struct{}{} })
	if command.Name != "owned" || got.calls != 0 {
		t.Fatalf("name %q, calls %d", command.Name, got.calls)
	}
	args := []string{"x"}
	if code := command.Run(args, stream, stream, io.Discard); code != 9 || got.calls != 1 || &got.args[0] != &args[0] || got.in != io.ReadCloser(stream) || got.out != io.WriteCloser(stream) || got.diagnostics != io.Writer(io.Discard) || closes != 0 {
		t.Fatalf("code %d, calls %d, args %q, closes %d", code, got.calls, got.args, closes)
	}
}
