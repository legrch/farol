package launch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/progress"
)

// occurrences stands for the Task module's counting flag value.
type occurrences struct {
	value string
	count int
}

func (o *occurrences) String() string { return o.value }
func (o *occurrences) Set(value string) error {
	o.value, o.count = value, o.count+1
	return nil
}

// spy records what the command asks of its caller.
type spy struct {
	host, temp occurrences
	native     bool
	read       *readSelection
	readErr    error

	raw      []byte
	decoded  *testLaunch
	shell    *shellSelection
	shellErr error

	serves   int
	ctx      context.Context
	profile  string
	launch   *testLaunch
	in       io.ReadCloser
	out      io.WriteCloser
	serveErr error
}

func (s *spy) dependencies() Dependencies[occurrences, *occurrences, *readSelection, *shellSelection] {
	return Dependencies[occurrences, *occurrences, *readSelection, *shellSelection]{
		DecodeRead: func(host, temp occurrences, native bool) (*readSelection, error) {
			s.host, s.temp, s.native = host, temp, native
			return s.read, s.readErr
		},
		DecodeShell: func(raw []byte, launch testLaunch) (*shellSelection, error) {
			s.raw, s.decoded = raw, &launch
			return s.shell, s.shellErr
		},
		ShellLimit: 8,
		Serve: func(ctx context.Context, profileID string, launch *testLaunch, in io.ReadCloser, out io.WriteCloser) error {
			s.serves++
			s.ctx, s.profile, s.launch, s.in, s.out = ctx, profileID, launch, in, out
			return s.serveErr
		},
	}
}

// stream fails the test run if the command itself uses it.
type stream struct{ name string }

func (*stream) Read([]byte) (int, error)  { panic("unexpected read") }
func (*stream) Write([]byte) (int, error) { panic("unexpected write") }
func (*stream) Close() error              { panic("unexpected close") }

func run(s *spy, descriptor int, args ...string) (int, string) {
	var diagnostics bytes.Buffer
	code := serve(s.dependencies(), descriptor, args, &stream{"in"}, &stream{"out"}, &diagnostics)
	return code, diagnostics.String()
}

// native is a start over a new private state directory, and that directory.
func native(t *testing.T, extra ...string) ([]string, string) {
	t.Helper()
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(state, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	return append([]string{"--state-directory=" + state}, extra...), state
}

func arguments(t *testing.T, extra ...string) []string {
	args, _ := native(t, extra...)
	return args
}

func TestNewNamesTheCommandAndAsksOnlyForDescriptorThree(t *testing.T) {
	s := &spy{}
	command := New(s.dependencies())
	if command.Name != "serve" || command.Run == nil {
		t.Fatalf("command = %q", command.Name)
	}
	var diagnostics bytes.Buffer
	for _, fd := range []string{"1", "2", "4"} {
		if code := command.Run(arguments(t, "--shell-support-fd="+fd), &stream{}, &stream{}, &diagnostics); code != 2 || diagnostics.Len() != 0 || s.serves != 0 {
			t.Fatal(fd, code, diagnostics.String())
		}
	}
	if code := command.Run([]string{"--profile=p"}, &stream{}, &stream{}, &diagnostics); code != 0 || s.serves != 1 {
		t.Fatal(code, s.serves)
	}
}

func TestServeWithoutAStateDirectoryHasNoLaunch(t *testing.T) {
	s := &spy{read: &readSelection{}}
	in, out := &stream{"in"}, &stream{"out"}
	var diagnostics bytes.Buffer
	code := serve(s.dependencies(), shellDescriptor, []string{"--profile", "p"}, in, out, &diagnostics)
	if code != 0 || diagnostics.Len() != 0 || s.serves != 1 || s.profile != "p" || s.launch != nil || s.in != in || s.out != out || s.native || s.host.count != 0 || s.temp.count != 0 {
		t.Fatalf("%d %q %+v", code, diagnostics.String(), s)
	}
	// The server has no deadline and no cancellation of its own here.
	if _, bounded := s.ctx.Deadline(); bounded || s.ctx.Done() != nil {
		t.Fatal("server context changed")
	}
}

// The launch is what the flags say over the profile the engine opened.
func TestServeCarriesEveryFlagAndTheOpenedProfileIntoTheLaunch(t *testing.T) {
	s := &spy{read: &readSelection{valid: true}}
	args, state := native(t,
		"--owner=o", "--computer=c", "--home=home", "--startup-mode=normal",
		"--host-lifetime=h", "--child-launch=k", "--previous-host-drain-confirmed",
		"--codex-read-host=a", "--codex-read-host=b", "--codex-read-temp=/tmp")
	code, diagnostics := run(s, shellDescriptor, args...)
	if code != 0 || diagnostics != "" || s.launch == nil {
		t.Fatalf("%d %q %+v", code, diagnostics, s.launch)
	}
	opened, err := profile.OpenExisting(state, "c")
	if err != nil {
		t.Fatal(err)
	}
	want := testLaunch{Profile: opened.Binding, OwnerID: "o", ComputerID: "c", Home: "home",
		StoreMode: "create", StartupMode: "normal", HostLifetimeID: "h", ChildLaunchID: "k", PreviousHostDrainConfirmed: true, SettingsMutations: true, CodexRead: s.read, StateDirectory: state}
	if *s.launch != want || s.profile != opened.Binding.ProfileID || !s.native || s.decoded != nil {
		t.Fatalf("%q %+v", s.profile, s.launch)
	}
	if s.host != (occurrences{"b", 2}) || s.temp != (occurrences{"/tmp", 1}) {
		t.Fatal("read flags", s.host, s.temp)
	}
	s = &spy{}
	if code, _ := run(s, shellDescriptor, arguments(t, "--desktop-lifetime-fds=4,5")...); code != 0 || s.launch.DesktopLifetime != [2]int{4, 5} {
		t.Fatalf("%d %+v", code, s.launch)
	}
}

// Without a named Computer the profile's own is taken, else a new one. A served
// profile is only opened, and without a host no settings are written.
func TestServeTakesTheRecordedComputer(t *testing.T) {
	args, state := native(t)
	first := &spy{}
	if code, diagnostics := run(first, shellDescriptor, args...); code != 0 {
		t.Fatal(code, diagnostics)
	}
	if first.launch.ComputerID == "" || first.launch.StoreMode != "create" || first.launch.SettingsMutations || profile.Recorded(state) != first.launch.ComputerID {
		t.Fatalf("%+v", first.launch)
	}
	if err := os.WriteFile(filepath.Join(state, "go-core", "computer", "computer-access.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := &spy{}
	if code, diagnostics := run(next, shellDescriptor, args...); code != 0 {
		t.Fatal(code, diagnostics)
	}
	if next.launch.ComputerID != first.launch.ComputerID || next.launch.StoreMode != "open" || next.profile != first.profile {
		t.Fatalf("%+v", next.launch)
	}
}

func TestServeReportsTheServerError(t *testing.T) {
	s := &spy{serveErr: errors.New("PROFILE_BINDING_INVALID")}
	if code, diagnostics := run(s, shellDescriptor, arguments(t)...); code != 1 || diagnostics != "farol backend: PROFILE_BINDING_INVALID\n" {
		t.Fatal(code, diagnostics)
	}
}

// A refused opening is said on the diagnostics and answers the peer's handshake
// with its code; the server never starts.
func TestServeAnswersTheHandshakeWithAnOpeningRefusal(t *testing.T) {
	for code, arrange := range map[profile.Code]func(state string) error{
		profile.Storage: func(state string) error { return os.Chmod(state, 0o755) },
		profile.Newer: func(state string) error {
			err := os.Mkdir(filepath.Join(state, "go-core"), 0o700)
			if err == nil {
				err = os.WriteFile(filepath.Join(state, "go-core", "profile.json"), []byte(`{"schema":"farol-native-profile/3"}`), 0o600)
			}
			return err
		},
		profile.PathRefused: func(state string) error { return nil },
	} {
		args, state := native(t, "--shell-support-fd=3")
		if code == profile.PathRefused {
			args = append(args, "--home="+filepath.Join(state, "absent"))
		}
		if err := arrange(state); err != nil {
			t.Fatal(err)
		}
		var hello, reply, diagnostics bytes.Buffer
		if err := ipc.WriteFrame(&hello, []byte(`{"id":"desktop-call:1"}`)); err != nil {
			t.Fatal(err)
		}
		s := &spy{}
		status := serve(s.dependencies(), filled(t, "payload"), args, io.NopCloser(&hello), buffer{&reply}, &diagnostics)
		answer, err := ipc.ReadFrame(&reply)
		if status != 1 || s.serves != 0 || diagnostics.String() != "farol backend: "+string(code)+"\n" || err != nil ||
			string(answer) != `{"jsonrpc":"2.0","id":"desktop-call:1","error":{"code":-32001,"message":"`+string(code)+`"}}` {
			t.Errorf("%s: %d %q %q %v", code, status, diagnostics.String(), answer, err)
		}
	}
}

type buffer struct{ *bytes.Buffer }

func (buffer) Close() error { return nil }

// Every refusal ends before the server, before the profile is opened and before
// the descriptor is touched, with the descriptor asked for.
func TestServeRefusesBeforeTheDescriptorAndTheServer(t *testing.T) {
	const readRefused = "CODEX_READ_LAUNCH_INVALID\n"
	_, state := native(t)
	asked := func(extra ...string) []string {
		return append([]string{"--state-directory=" + state, "--shell-support-fd=3"}, extra...)
	}
	for name, c := range map[string]struct {
		args        []string
		readRefused bool
		diagnostics string
	}{
		"parse":                   {args: asked("--unknown"), diagnostics: "flag provided but not defined: -unknown\n"},
		"removed root":            {args: asked("--profile-root=/root"), diagnostics: "flag provided but not defined: -profile-root\n"},
		"removed store mode":      {args: asked("--store-mode=open"), diagnostics: "flag provided but not defined: -store-mode\n"},
		"removed mutations":       {args: asked("--settings-mutations"), diagnostics: "flag provided but not defined: -settings-mutations\n"},
		"positional":              {args: asked("extra"), readRefused: true},
		"nothing":                 {args: []string{"--shell-support-fd=3"}, readRefused: true},
		"profile with a state":    {args: asked("--profile=p"), readRefused: true},
		"startup mode":            {args: asked("--startup-mode=other"), readRefused: true},
		"read before fresh":       {args: asked("--startup-mode=fresh"), readRefused: true, diagnostics: readRefused},
		"fresh without host":      {args: asked("--startup-mode=fresh", "--child-launch=k")},
		"fresh without child":     {args: asked("--startup-mode=fresh", "--host-lifetime=h")},
		"fresh with drain":        {args: asked("--startup-mode=fresh", "--host-lifetime=h", "--child-launch=k", "--previous-host-drain-confirmed")},
		"fresh without state":     {args: []string{"--profile=p", "--startup-mode=fresh", "--host-lifetime=h", "--child-launch=k"}},
		"profile with the fd":     {args: []string{"--profile=p", "--shell-support-fd=3"}},
		"profile with an owner":   {args: []string{"--profile=p", "--owner=o"}},
		"profile with a computer": {args: []string{"--profile=p", "--computer=c"}},
		"profile with a lifetime": {args: []string{"--profile=p", "--desktop-lifetime-fds=4,5"}},
		"empty state":             {args: []string{"--state-directory=", "--shell-support-fd=3"}},
		"relative state":          {args: []string{"--state-directory=state", "--shell-support-fd=3"}},
		"unclean state":           {args: []string{"--state-directory=/state/../state", "--shell-support-fd=3"}},
		"trailing slash state":    {args: []string{"--state-directory=/state/", "--shell-support-fd=3"}},
		"control in state":        {args: []string{"--state-directory=/st\nate", "--shell-support-fd=3"}},
		"other lifetime fds":      {args: asked("--desktop-lifetime-fds=5,4")},
		"repeated state":          {args: asked("--state-directory=/state")},
	} {
		s := &spy{}
		if c.readRefused {
			s.readErr = errors.New("CODEX_READ_LAUNCH_INVALID")
		}
		descriptor := filled(t, "payload")
		code, diagnostics := run(s, descriptor, c.args...)
		// The flag package appends its usage to a parse refusal.
		if code != 2 || s.serves != 0 || s.decoded != nil || !strings.HasPrefix(diagnostics, c.diagnostics) || c.diagnostics == "" && diagnostics != "" {
			t.Error(name, code, diagnostics)
		}
		left := make([]byte, 16)
		if n, err := syscall.Read(descriptor, left); err != nil || string(left[:n]) != "payload" {
			t.Error(name, "descriptor was touched", n, err)
			continue
		}
		_ = syscall.Close(descriptor)
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatal("a refused start opened the profile", entries, err)
	}
}

// The server gets a context whose long reads are told on the diagnostics, which
// is where the desktop looks for them.
func TestTheServerContextReportsReadsOnTheDiagnostics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &spy{}
		var diagnostics bytes.Buffer
		told := telling(s.dependencies(), &diagnostics)
		if err := told.Serve(context.Background(), "p", nil, &stream{"in"}, &stream{"out"}); err != nil || s.serves != 1 || s.profile != "p" {
			t.Fatal(err, s.serves, s.profile)
		}
		stop := progress.Report(s.ctx)
		progress.Add(s.ctx, 3)
		time.Sleep(1500 * time.Millisecond)
		stop()
		if got := diagnostics.String(); got != "farol-reading 3\n" {
			t.Fatalf("%q", got)
		}
	})
}
