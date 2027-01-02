package launch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	profilesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
	profilerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/profile"
	nativeprofile "github.com/legrch/farol/pkg/profile"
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
	host    occurrences
	temp    occurrences
	native  bool
	read    *readSelection
	readErr error

	raw      []byte
	decoded  *testLaunch
	shell    *shellSelection
	shellErr error

	saved    string
	savedErr error
	refused  []string

	serves   int
	ctx      context.Context
	profile  string
	launch   *testLaunch
	in       io.ReadCloser
	out      io.WriteCloser
	serveErr error

	checks   int
	checked  string
	checkErr error
}

func (s *spy) dependencies() Deps[occurrences, *occurrences, *readSelection, *shellSelection] {
	return Deps[occurrences, *occurrences, *readSelection, *shellSelection]{
		DecodeRead: func(host, temp occurrences, native bool) (*readSelection, error) {
			s.host, s.temp, s.native = host, temp, native
			return s.read, s.readErr
		},
		DecodeShell: func(raw []byte, launch testLaunch) (*shellSelection, error) {
			s.raw, s.decoded = raw, &launch
			return s.shell, s.shellErr
		},
		ShellLimit: 8,
		Profiles: func() Profiles {
			return profilesvc.New(profilesvc.Deps{Profiles: profilerepo.Repo{},
				Saved: savedSettings(func(string) (string, error) { return s.saved, s.savedErr })})
		},
		Identifier: func(id string) bool { return id != "" && id[0] != '-' },
		Refuse: func(_ io.Reader, _ io.Writer, code string) error {
			s.refused = append(s.refused, code)
			return nil
		},
		Serve: func(ctx context.Context, profileID string, launch *testLaunch, in io.ReadCloser, out io.WriteCloser) error {
			s.serves++
			s.ctx, s.profile, s.launch, s.in, s.out = ctx, profileID, launch, in, out
			return s.serveErr
		},
		Check: func(_ context.Context, profileID string, in io.ReadCloser, out io.WriteCloser) error {
			s.checks++
			s.checked, s.in, s.out = profileID, in, out
			return s.checkErr
		},
	}
}

// stream fails the test run if the command itself uses it.
type stream struct {
	name string
}

func (*stream) Read([]byte) (int, error)  { panic("unexpected read") }
func (*stream) Write([]byte) (int, error) { panic("unexpected write") }
func (*stream) Close() error              { panic("unexpected close") }

func run(s *spy, descriptor int, args ...string) (int, string) {
	var diagnostics bytes.Buffer
	code := serve(s.dependencies(), descriptor, args, &stream{"in"}, &stream{"out"}, &diagnostics)
	return code, diagnostics.String()
}

// private is a new private directory by its real path, below a parent the
// profile policy accepts on every platform: the shared sticky /tmp is not one.
func private(t *testing.T) string {
	t.Helper()
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "..", "_output", "tmp"))
	if err == nil {
		err = os.MkdirAll(parent, 0o700)
	}
	var directory string
	if err == nil {
		directory, err = os.MkdirTemp(parent, "serve-")
	}
	if err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(directory) })
		directory, err = filepath.EvalSymlinks(directory)
	}
	if err != nil {
		t.Fatal(err)
	}
	return directory
}

// native is a start of an owner over a new private state directory, and that
// directory. A flag given again replaces the first.
func native(t *testing.T, extra ...string) ([]string, string) {
	t.Helper()
	state := private(t)
	return append([]string{"--state-directory=" + state, "--owner=o", "--home=" + state}, extra...), state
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

func TestBindingKeepsEveryField(t *testing.T) {
	got := binding(profile.Binding{
		ProfileID: "p",
		Root:      "/r",
		Device:    1,
		Inode:     2,
	})
	if got != (nativeprofile.Binding{
		ProfileID: "p",
		Root:      "/r",
		Device:    1,
		Inode:     2,
	}) {
		t.Fatalf("%+v", got)
	}
}

// The launch is what the flags say over the profile the engine opened.
func TestServeCarriesEveryFlagAndTheOpenedProfileIntoTheLaunch(t *testing.T) {
	s := &spy{read: &readSelection{valid: true}}
	const computer = "0b0f8d5e-6c1a-4f0e-9d3b-1a2b3c4d5e6f"
	args, state := native(t,
		"--build-environment=preview", "--account-home=/owner",
		"--computer="+computer, "--startup-mode=normal",
		"--host-lifetime=h", "--child-launch=k", "--previous-host-drain-confirmed",
		"--codex-read-host=a", "--codex-read-host=b", "--codex-read-temp=/tmp")
	code, diagnostics := run(s, shellDescriptor, args...)
	if code != 0 || diagnostics != "" || s.launch == nil {
		t.Fatalf("%d %q %+v", code, diagnostics, s.launch)
	}
	opened, err := nativeprofile.Open(state, computer)
	if err != nil {
		t.Fatal(err)
	}
	want := testLaunch{
		Profile:                    opened.Binding,
		OwnerID:                    "o",
		ComputerID:                 computer,
		Home:                       state,
		BuildEnvironment:           "preview",
		AccountHome:                "/owner",
		StoreMode:                  "create",
		StartupMode:                "normal",
		HostLifetimeID:             "h",
		ChildLaunchID:              "k",
		PreviousHostDrainConfirmed: true,
		SettingsMutations:          true,
		CodexRead:                  s.read,
		StateDirectory:             state,
	}
	if *s.launch != want || s.profile != opened.Binding.ProfileID || !s.native || s.decoded != nil {
		t.Fatalf("%q %+v", s.profile, s.launch)
	}
	if s.host != (occurrences{"b", 2}) || s.temp != (occurrences{"/tmp", 1}) {
		t.Fatal("read flags", s.host, s.temp)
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
	if first.launch.ComputerID == "" || first.launch.StoreMode != "create" || first.launch.SettingsMutations || nativeprofile.Recorded(state) != first.launch.ComputerID {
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
// with its code; the server never starts, and nothing is made or changed.
func TestServeRefusesAProfileBeforeAnythingIsMade(t *testing.T) {
	const computer, other = "0b0f8d5e-6c1a-4f0e-9d3b-1a2b3c4d5e6f", "1c1f9e6f-7d2b-4a1f-8e4c-2b3c4d5e6f70"
	marker := func(state, content string) error {
		err := os.Mkdir(filepath.Join(state, "go-core"), 0o700)
		if err == nil {
			err = os.WriteFile(filepath.Join(state, "go-core", "profile.json"), []byte(content), 0o600)
		}
		return err
	}
	recorded := func(state string) error {
		return marker(state, `{"schema":"farol-native-profile/2","profileId":"p","computerId":"`+computer+`"}`)
	}
	for name, c := range map[string]struct {
		code    nativeprofile.Code
		args    []string
		saved   string
		unread  bool
		arrange func(state string) error
	}{
		"a state directory open to others": {
			code:    nativeprofile.Storage,
			arrange: func(state string) error { return os.Chmod(state, 0o755) },
		},
		"a newer profile": {
			code:   nativeprofile.Newer,
			args:   []string{"--owner=-bad"},
			unread: true,
			arrange: func(state string) error {
				return marker(state, `{"schema":"farol-native-profile/3"}`)
			},
		},
		"an invalid owner":               {code: nativeprofile.Invalid, args: []string{"--owner=-bad"}},
		"an invalid computer":            {code: nativeprofile.Invalid, args: []string{"--computer=-bad"}},
		"a new computer that is no UUID": {code: nativeprofile.Invalid, args: []string{"--computer=computer"}},
		"a relative home":                {code: nativeprofile.Invalid, args: []string{"--home=home"}},
		"an absent home":                 {code: nativeprofile.PathRefused, args: []string{"--home=/farol-absent"}},
		"half a host":                    {code: nativeprofile.Invalid, args: []string{"--host-lifetime=h"}},
		"another computer than the settings": {
			code:  nativeprofile.Code(domain.ErrProfileComputer.Error()),
			args:  []string{"--computer=" + other},
			saved: computer,
		},
		"another computer than the marker": {
			code:    nativeprofile.Code(domain.ErrProfileComputer.Error()),
			args:    []string{"--computer=" + other},
			arrange: recorded,
		},
		"settings and marker that differ": {
			code:    nativeprofile.Code(domain.ErrProfileComputer.Error()),
			saved:   other,
			arrange: recorded,
		},
		"settings that cannot be read": {
			code:   nativeprofile.Code(domain.ErrProfileSettings.Error()),
			args:   []string{"--computer=" + computer},
			unread: true,
		},
	} {
		args, state := native(t, append([]string{"--shell-support-fd=3"}, c.args...)...)
		if c.arrange != nil {
			if err := c.arrange(state); err != nil {
				t.Fatal(err)
			}
		}
		before := tree(t, state)
		s := &spy{saved: c.saved}
		if c.unread {
			s.savedErr = errors.New("unclassified read error")
		}
		status, diagnostics := run(s, filled(t, "payload"), args...)
		if status != 1 || s.serves != 0 || diagnostics != "farol backend: "+string(c.code)+"\n" || !slices.Equal(s.refused, []string{string(c.code)}) {
			t.Errorf("%s: %d %q %v", name, status, diagnostics, s.refused)
		}
		if after := tree(t, state); !slices.Equal(before, after) {
			t.Error(name, before, after)
		}
	}
}

// tree is every entry below a directory with its mode and bytes.
func tree(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		var content []byte
		if info.Mode().IsRegular() {
			content, err = os.ReadFile(path)
		}
		entries = append(entries, path+" "+info.Mode().String()+" "+string(content))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return entries
}

// The saved settings name the Computer of a start that names none.
func TestServeTakesTheSavedComputer(t *testing.T) {
	s := &spy{saved: "0b0f8d5e-6c1a-4f0e-9d3b-1a2b3c4d5e6f"}
	args, state := native(t)
	if code, diagnostics := run(s, shellDescriptor, args...); code != 0 || s.launch.ComputerID != s.saved || nativeprofile.Recorded(state) != s.saved {
		t.Fatal(code, diagnostics)
	}
}

func TestFlagErrorsDoNotWaitForAHandshake(t *testing.T) {
	for _, arg := range []string{"-h", "--help", "--unknown", "--shell-support-fd=bad"} {
		t.Run(arg, func(t *testing.T) {
			input, writer := io.Pipe()
			defer input.Close()
			defer writer.Close()
			deps := (&spy{}).dependencies()
			deps.Refuse = func(in io.Reader, _ io.Writer, _ string) error {
				_, err := in.Read(make([]byte, 1))
				return err
			}
			done := make(chan int, 1)
			go func() { done <- New(deps).Run([]string{arg}, input, &stream{"out"}, io.Discard) }()
			select {
			case status := <-done:
				if status != 2 {
					t.Fatal(status)
				}
			case <-time.After(time.Second):
				t.Fatal("waiting for input after a flag error")
			}
		})
	}
}

func TestCheckSettingsRefusesBeforeOpening(t *testing.T) {
	for schema, want := range map[string]string{
		"2": "SETTINGS_COMPUTER_MISMATCH",
		"3": string(nativeprofile.Newer),
	} {
		state := private(t)
		root := filepath.Join(state, "go-core")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		marker := `{"schema":"farol-native-profile/` + schema + `","profileId":"p","computerId":"0b0f8d5e-6c1a-4f0e-9d3b-1a2b3c4d5e6f"}`
		if err := os.WriteFile(filepath.Join(root, "profile.json"), []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
		before := tree(t, state)
		s := &spy{saved: "1c1f9e6f-7d2b-4a1f-8e4c-2b3c4d5e6f70"}
		status, _ := run(s, -1, "--profile=settings-check", "--check-settings="+state)
		if status != 1 || s.serves != 0 || s.checks != 0 || !slices.Equal(s.refused, []string{want}) || !slices.Equal(before, tree(t, state)) {
			t.Error(schema, status, s.refused)
		}
	}
}

// A check that passes, and one whose handshake fails, never reach the server of
// a profile.
func TestCheckSettingsServesOnlyItsHandshake(t *testing.T) {
	for name, c := range map[string]struct {
		err         error
		status      int
		diagnostics string
	}{
		"passed": {},
		"failed": {
			err:         errors.New("pipe failed"),
			status:      1,
			diagnostics: "farol backend: pipe failed\n",
		},
	} {
		s := &spy{checkErr: c.err}
		state := private(t)
		status, diagnostics := run(s, -1, "--profile=settings-check", "--check-settings="+state)
		if status != c.status || diagnostics != c.diagnostics || s.checks != 1 || s.checked != "settings-check" || s.serves != 0 || len(s.refused) != 0 || len(tree(t, state)) != 1 {
			t.Error(name, status, diagnostics, s.checks, s.checked, s.serves, s.refused)
		}
	}
}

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
		parseError  bool
		readRefused bool
		diagnostics string
	}{
		"parse": {
			args:        asked("--unknown"),
			parseError:  true,
			diagnostics: "flag provided but not defined: -unknown\n",
		},
		"removed root": {
			args:        asked("--profile-root=/root"),
			parseError:  true,
			diagnostics: "flag provided but not defined: -profile-root\n",
		},
		"removed store mode": {
			args:        asked("--store-mode=open"),
			parseError:  true,
			diagnostics: "flag provided but not defined: -store-mode\n",
		},
		"removed mutations": {
			args:        asked("--settings-mutations"),
			parseError:  true,
			diagnostics: "flag provided but not defined: -settings-mutations\n",
		},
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
		"empty state":             {args: []string{"--state-directory=", "--shell-support-fd=3"}},
		"relative state":          {args: []string{"--state-directory=state", "--shell-support-fd=3"}},
		"unclean state":           {args: []string{"--state-directory=/state/../state", "--shell-support-fd=3"}},
		"trailing slash state":    {args: []string{"--state-directory=/state/", "--shell-support-fd=3"}},
		"control in state":        {args: []string{"--state-directory=/st\nate", "--shell-support-fd=3"}},
		"profile build":           {args: []string{"--profile=p", "--build-environment=dev", "--shell-support-fd=3"}},
		"empty build":             {args: asked("--build-environment=")},
		"unknown build":           {args: asked("--build-environment=other")},
		"duplicate build":         {args: asked("--build-environment=dev", "--build-environment=preview")},
		"account without build":   {args: asked("--account-home=/owner")},
		"account in dev":          {args: asked("--build-environment=dev", "--account-home=/owner")},
		"account relative":        {args: asked("--build-environment=preview", "--account-home=relative")},
		"repeated state":          {args: asked("--state-directory=/state")},
	} {
		s := &spy{}
		if c.readRefused {
			s.readErr = errors.New("CODEX_READ_LAUNCH_INVALID")
		}
		descriptor := filled(t, "payload")
		code, diagnostics := run(s, descriptor, c.args...)
		// The flag package appends its usage to a parse refusal.
		want := []string{string(nativeprofile.Invalid)}
		if c.parseError {
			want = nil
		}
		if code != 2 || !slices.Equal(s.refused, want) || s.serves != 0 || s.decoded != nil || !strings.HasPrefix(diagnostics, c.diagnostics) || c.diagnostics == "" && diagnostics != "" {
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

type savedSettings func(string) (string, error)

func (f savedSettings) SavedComputer(directory string) (string, error) {
	return f(directory)
}
