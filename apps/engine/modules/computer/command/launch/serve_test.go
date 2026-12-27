package launch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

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

func native(extra ...string) []string {
	return append([]string{"--profile=p", "--profile-root=/root", "--profile-device=7", "--profile-inode=9"}, extra...)
}

func TestNewNamesTheCommandAndAsksOnlyForDescriptorThree(t *testing.T) {
	s := &spy{}
	command := New(s.dependencies())
	if command.Name != "serve" || command.Run == nil {
		t.Fatalf("command = %q", command.Name)
	}
	var diagnostics bytes.Buffer
	for _, fd := range []string{"1", "2", "4"} {
		if code := command.Run(native("--shell-support-fd="+fd), &stream{}, &stream{}, &diagnostics); code != 2 || diagnostics.Len() != 0 || s.serves != 0 {
			t.Fatal(fd, code, diagnostics.String())
		}
	}
	if code := command.Run([]string{"--profile=p"}, &stream{}, &stream{}, &diagnostics); code != 0 || s.serves != 1 {
		t.Fatal(code, s.serves)
	}
}

func TestServeWithoutARootHasNoLaunch(t *testing.T) {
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

func TestServeCarriesEveryFlagIntoTheLaunch(t *testing.T) {
	s := &spy{read: &readSelection{valid: true}}
	code, diagnostics := run(s, shellDescriptor, native(
		"--owner=o", "--computer=c", "--home=/home", "--store-mode=open", "--startup-mode=normal",
		"--host-lifetime=h", "--child-launch=k", "--previous-host-drain-confirmed", "--settings-mutations",
		"--codex-read-host=a", "--codex-read-host=b", "--codex-read-temp=/tmp", "--state-directory=/state/farol")...)
	want := testLaunch{Profile: profile.Binding{ProfileID: "p", Root: "/root", Device: 7, Inode: 9}, OwnerID: "o", ComputerID: "c", Home: "/home",
		StoreMode: "open", StartupMode: "normal", HostLifetimeID: "h", ChildLaunchID: "k", PreviousHostDrainConfirmed: true, SettingsMutations: true, CodexRead: s.read, StateDirectory: "/state/farol"}
	if code != 0 || diagnostics != "" || s.launch == nil || *s.launch != want || s.profile != "p" || !s.native || s.decoded != nil {
		t.Fatalf("%d %q %+v", code, diagnostics, s.launch)
	}
	if s.host != (occurrences{"b", 2}) || s.temp != (occurrences{"/tmp", 1}) {
		t.Fatal("read flags", s.host, s.temp)
	}
	s = &spy{}
	if code, _ := run(s, shellDescriptor, native("--desktop-lifetime-fds=4,5")...); code != 0 || s.launch.DesktopLifetime != [2]int{4, 5} {
		t.Fatalf("%d %+v", code, s.launch)
	}
	// Defaults stay what they are: an unset flag is not invented.
	s = &spy{}
	if code, _ := run(s, shellDescriptor, native()...); code != 0 || *s.launch != (testLaunch{Profile: want.Profile, StartupMode: "normal"}) {
		t.Fatalf("%d %+v", code, s.launch)
	}
}

func TestServeReportsTheServerError(t *testing.T) {
	s := &spy{serveErr: errors.New("PROFILE_BINDING_INVALID")}
	if code, diagnostics := run(s, shellDescriptor, native()...); code != 1 || diagnostics != "farol backend: PROFILE_BINDING_INVALID\n" {
		t.Fatal(code, diagnostics)
	}
}

// Every refusal ends before the server and before the descriptor is touched,
// with the descriptor asked for.
func TestServeRefusesBeforeTheDescriptorAndTheServer(t *testing.T) {
	const readRefused = "CODEX_READ_LAUNCH_INVALID\n"
	asked := func(extra ...string) []string { return native(append([]string{"--shell-support-fd=3"}, extra...)...) }
	for name, c := range map[string]struct {
		args        []string
		readRefused bool
		diagnostics string
	}{
		"parse":                   {args: asked("--unknown"), diagnostics: "flag provided but not defined: -unknown\n"},
		"positional":              {args: asked("extra"), readRefused: true},
		"no profile":              {args: []string{"--profile-root=/root", "--shell-support-fd=3"}, readRefused: true},
		"startup mode":            {args: asked("--startup-mode=other"), readRefused: true},
		"read before fresh":       {args: asked("--startup-mode=fresh"), readRefused: true, diagnostics: readRefused},
		"read before identity":    {args: asked("--profile-device=01"), readRefused: true, diagnostics: readRefused},
		"fresh without store":     {args: asked("--startup-mode=fresh", "--host-lifetime=h", "--child-launch=k")},
		"fresh without host":      {args: asked("--startup-mode=fresh", "--store-mode=open", "--child-launch=k")},
		"fresh without child":     {args: asked("--startup-mode=fresh", "--store-mode=open", "--host-lifetime=h")},
		"fresh with drain":        {args: asked("--startup-mode=fresh", "--store-mode=open", "--host-lifetime=h", "--child-launch=k", "--previous-host-drain-confirmed")},
		"fresh without root":      {args: asked("--profile-root=", "--startup-mode=fresh", "--store-mode=open", "--host-lifetime=h", "--child-launch=k")},
		"device":                  {args: asked("--profile-device=0")},
		"padded device":           {args: asked("--profile-device=07")},
		"inode":                   {args: asked("--profile-inode=+9")},
		"rootless with the fd":    {args: []string{"--profile=p", "--shell-support-fd=3"}},
		"rootless with mutations": {args: []string{"--profile=p", "--settings-mutations"}},
		"rootless with a state":   {args: []string{"--profile=p", "--state-directory=/state"}},
		"empty state":             {args: asked("--state-directory=")},
		"relative state":          {args: asked("--state-directory=state")},
		"unclean state":           {args: asked("--state-directory=/state/../state")},
		"trailing slash state":    {args: asked("--state-directory=/state/")},
		"control in state":        {args: asked("--state-directory=/st\nate")},
		"other lifetime fds":      {args: asked("--desktop-lifetime-fds=5,4")},
		"rootless with lifetime":  {args: []string{"--profile=p", "--desktop-lifetime-fds=4,5"}},
		"repeated state":          {args: asked("--state-directory=/state", "--state-directory=/state")},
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
