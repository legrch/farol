package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// CPU control/binding tests ONLY. Fake native facts are explicit measurements,
// not kernel, native filesystem, sandbox installation, release or live evidence.
// No test invokes nativePlatformFacts, exec, version commands or a host probe.
type platformFactsDouble struct {
	actual      platformFacts
	owner       uint32
	backendPath string
	files       map[string]platformFileFacts
	directories map[string]platformDirectoryFacts
	err         error
	afterFile   func()
	reads       int
}

func (f *platformFactsDouble) effectiveUID() uint32 { return f.owner }
func (f *platformFactsDouble) platform(context.Context) (platformFacts, error) {
	f.reads++
	return f.actual, f.err
}
func (f *platformFactsDouble) backend(context.Context) (string, error) {
	f.reads++
	return f.backendPath, f.err
}
func (f *platformFactsDouble) file(_ context.Context, path string) (platformFileFacts, error) {
	f.reads++
	if f.afterFile != nil {
		f.afterFile()
	}
	value, ok := f.files[path]
	if !ok {
		return platformFileFacts{}, errors.New("missing fake file")
	}
	return value, f.err
}
func (f *platformFactsDouble) directory(_ context.Context, path string) (platformDirectoryFacts, error) {
	f.reads++
	value, ok := f.directories[path]
	if !ok {
		return platformDirectoryFacts{}, errors.New("missing fake directory")
	}
	return value, f.err
}

type platformFixture struct {
	descriptor RootScopedPlatformSupport
	facts      *platformFactsDouble
	clock      *testClock
	policy     SeatbeltSelection
	original   Command
}

func platformFixtureCPU(t *testing.T) platformFixture {
	t.Helper()
	policy, command := rootScopedFixture(t)
	command.Executable = "/bin/bash"
	policy.Executables = []ExecutablePin{{command.Executable, command.ExecutableSHA256}}
	descriptor := RootScopedPlatformSupport{
		ReleaseID:           "fake-release",
		QualificationSHA256: strings.Repeat("c", 64),
		CompilerSHA256:      strings.Repeat("d", 64),
		OS:                  "darwin",
		OSBuild:             "25A123",
		Architecture:        "arm64",
		Compiler:            rootScopedPlatformCompiler,
		FilesystemClass:     rootScopedPlatformClass,
		HostTrust:           rootScopedPlatformTrust,
		Backend:             ExecutablePin{"/Users/owner/Applications/Farol.app/Contents/Resources/backend", strings.Repeat("e", 64)},
		Mechanism:           ExecutablePin{seatbeltExecutable, policy.MechanismSHA256},
		Imports:             []ExecutablePin{{"/usr/share/sandbox/dyld-support.sb", strings.Repeat("a", 64)}},
		Executables:         slices.Clone(policy.Executables),
	}
	policy.ProtectedImages = []ExecutablePin{descriptor.Backend}
	command.Environment = seatbeltEnvironment(policy, command.Write)
	bound, err := (&Seatbelt{selection: policy}).bind(command)
	if err != nil {
		t.Fatal(err)
	}
	facts := &platformFactsDouble{
		actual:      platformFacts{descriptor.OS, descriptor.OSBuild, descriptor.Architecture},
		owner:       501,
		backendPath: descriptor.Backend.Path,
		files:       map[string]platformFileFacts{},
		directories: map[string]platformDirectoryFacts{},
	}
	for i, pin := range platformPins(descriptor) {
		mode, uid := os.FileMode(0755), uint32(501)
		if i == 1 {
			uid = 0
		}
		if i >= 2 && i < 2+len(descriptor.Imports) {
			mode, uid = 0644, 0
		}
		facts.files[pin.Path] = platformFileFacts{
			identity: authority.RootIdentity{
				Device: "1",
				Inode:  pin.Path,
			},
			size:   4096,
			path:   pin.Path,
			sha256: pin.SHA256,
			mode:   mode,
			uid:    uid,
			links:  1,
		}
	}
	for _, path := range []string{bound.Root, bound.Cwd, policy.Scratch} {
		identity := authority.RootIdentity{
			Device: "1",
			Inode:  "scope",
		}
		if path == bound.Root {
			identity = bound.RootIdentity
		}
		if path == policy.Scratch {
			identity = policy.ScratchIdentity
		}
		facts.directories[path] = platformDirectoryFacts{path, "apfs", "/System/Volumes/Data", identity, true, false, ""}
	}
	return platformFixture{descriptor, facts, &testClock{time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}, policy, bound}
}
func (f platformFixture) strategy(t *testing.T) *RootScopedPlatformStrategy {
	t.Helper()
	s, err := newRootScopedPlatformStrategy(context.Background(), f.descriptor, f.clock, f.facts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func (f platformFixture) selectCommand(t *testing.T) *RootScopedPlatformSelection {
	t.Helper()
	selection, err := f.strategy(t).Select(context.Background(), f.policy, f.original)
	if err != nil {
		t.Fatal(err)
	}
	return selection
}
func (f platformFixture) qualify(t *testing.T) (*RootScopedPlatformSelection, *RootScopedPlatformQualification, time.Time) {
	t.Helper()
	s := f.selectCommand(t)
	deadline := f.clock.value.Add(10 * time.Second)
	q, err := s.BindInvocation(context.Background(), f.original, s.WrappedCommand(), deadline)
	if err != nil {
		t.Fatal(err)
	}
	return s, q, deadline
}

// The profile's own arguments grow with the folders. They must leave the caller
// the whole of the caller's own limits.
func TestRootScopedPlatformAdmitsEveryFolderBesideTheLongestCommand(t *testing.T) {
	f := platformFixtureCPU(t)
	for i := len(f.policy.Snapshot.Participant.Grant.Workspaces); i < 64; i++ {
		root := fmt.Sprintf("/Users/owner/Documents/clients/2030/archive/services/backend/project-%02d", i)
		addRootScope(&f.policy, fmt.Sprintf("folder-%02d", i), root, authority.WriteAccess)
		f.facts.directories[root] = platformDirectoryFacts{root, "apfs", "/System/Volumes/Data", authority.RootIdentity{
			Device: "1",
			Inode:  "29",
		}, true, false, ""}
	}
	command := copyCommand(f.original)
	command.Confinement = nil
	command.Args = slices.Repeat([]string{"a"}, commandArguments)
	size := 0
	for _, text := range command.Args {
		size += len(text)
	}
	command.Args[0] = strings.Repeat("a", commandTextBytes-size+1)
	command, err := (&Seatbelt{selection: f.policy}).bind(command)
	if err != nil {
		t.Fatal(err)
	}
	f.original = command
	selected, _, _ := f.qualify(t)
	wrapped := selected.WrappedCommand()
	if len(wrapped.Args) <= commandArguments || !slices.Equal(wrapped.Args[len(wrapped.Args)-commandArguments:], command.Args) {
		t.Fatal("the fixture does not pass the caller's own limit", len(wrapped.Args))
	}
	for name, change := range map[string]func(*Command){
		"one argument more": func(c *Command) { c.Args = append(c.Args, "") },
		"one byte more":     func(c *Command) { c.Args[0] += "a" },
	} {
		longer := copyCommand(command)
		change(&longer)
		if validCommand(longer) {
			t.Error("accepted", name)
		}
	}
}

func TestRootScopedPlatformDescriptorRefusesMissingUnknownOrMalformed(t *testing.T) {
	cases := map[string]func(*RootScopedPlatformSupport){
		"empty":             func(d *RootScopedPlatformSupport) { *d = RootScopedPlatformSupport{} },
		"release":           func(d *RootScopedPlatformSupport) { d.ReleaseID = "untrusted receipt/path" },
		"no-qualification":  func(d *RootScopedPlatformSupport) { d.QualificationSHA256 = "" },
		"zero-proof":        func(d *RootScopedPlatformSupport) { d.QualificationSHA256 = strings.Repeat("0", 64) },
		"compiler-source":   func(d *RootScopedPlatformSupport) { d.CompilerSHA256 = "" },
		"compiler-family":   func(d *RootScopedPlatformSupport) { d.Compiler = "legacy" },
		"non-darwin":        func(d *RootScopedPlatformSupport) { d.OS = "linux" },
		"wildcard-build":    func(d *RootScopedPlatformSupport) { d.OSBuild = "25*" },
		"unknown-arch":      func(d *RootScopedPlatformSupport) { d.Architecture = "any" },
		"filesystem":        func(d *RootScopedPlatformSupport) { d.FilesystemClass = "remote" },
		"host-assumption":   func(d *RootScopedPlatformSupport) { d.HostTrust = "" },
		"mechanism":         func(d *RootScopedPlatformSupport) { d.Mechanism.Path = "/custom/sandbox" },
		"imports-missing":   func(d *RootScopedPlatformSupport) { d.Imports = nil },
		"import-name":       func(d *RootScopedPlatformSupport) { d.Imports[0].Path = "/usr/share/sandbox/unrelated.sb" },
		"import-outside-os": func(d *RootScopedPlatformSupport) { d.Imports[0].Path = "/Users/owner/dyld-support.sb" },
		"exec-missing":      func(d *RootScopedPlatformSupport) { d.Executables = nil },
		"pin-conflict":      func(d *RootScopedPlatformSupport) { d.Executables[0].Path = d.Backend.Path },
		"uppercase-digest":  func(d *RootScopedPlatformSupport) { d.Backend.SHA256 = strings.Repeat("E", 64) },
		"pin-count":         func(d *RootScopedPlatformSupport) { d.Executables = make([]ExecutablePin, 17) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := platformFixtureCPU(t)
			change(&f.descriptor)
			if q, err := newRootScopedPlatformStrategy(context.Background(), f.descriptor, f.clock, f.facts); err == nil || q != nil {
				t.Fatal("bad support accepted")
			}
			if f.facts.reads != 0 {
				t.Fatal("malformed descriptor reached native facts")
			}
		})
	}
	if s, err := NewRootScopedPlatformStrategy(context.Background(), RootScopedPlatformSupport{}, &testClock{}); err == nil || s != nil {
		t.Fatal("public constructor accepted empty support")
	}
}

func TestRootScopedPlatformNativeFactsRefuseDriftAndWrongOwners(t *testing.T) {
	cases := map[string]func(platformFixture){
		"empty-file": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.size = 0
			f.facts.files[p] = v
		},
		"oversize-file": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.size = 128*1024*1024 + 1
			f.facts.files[p] = v
		},
		"no-file-identity": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.identity.Inode = ""
			f.facts.files[p] = v
		},
		"OS":           func(f platformFixture) { f.facts.actual.os = "linux" },
		"build":        func(f platformFixture) { f.facts.actual.build = "25B999" },
		"architecture": func(f platformFixture) { f.facts.actual.arch = "amd64" },
		"backend-path": func(f platformFixture) { f.facts.backendPath = "/another/backend" },
		"unknown":      func(f platformFixture) { f.facts.err = errors.New("unknown measurement") },
		"mechanism-owner": func(f platformFixture) {
			p := f.descriptor.Mechanism.Path
			v := f.facts.files[p]
			v.uid = 501
			f.facts.files[p] = v
		},
		"import-owner": func(f platformFixture) {
			p := f.descriptor.Imports[0].Path
			v := f.facts.files[p]
			v.uid = 501
			f.facts.files[p] = v
		},
		"foreign-owner": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.uid = 777
			f.facts.files[p] = v
		},
		"group-write": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.mode = 0775
			f.facts.files[p] = v
		},
		"world-write": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.mode = 0757
			f.facts.files[p] = v
		},
		"symlink": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.mode |= os.ModeSymlink
			f.facts.files[p] = v
		},
		"nonregular": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.mode |= os.ModeDir
			f.facts.files[p] = v
		},
		"noexec": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.mode = 0644
			f.facts.files[p] = v
		},
		"multilink": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.links = 2
			f.facts.files[p] = v
		},
		"named-alias": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.path = "/alias"
			f.facts.files[p] = v
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := platformFixtureCPU(t)
			change(f)
			if _, err := newRootScopedPlatformStrategy(context.Background(), f.descriptor, f.clock, f.facts); err == nil {
				t.Fatal("drift accepted")
			}
		})
	}
	// EVERY pinned dependency is checked against an independently supplied hash.
	f := platformFixtureCPU(t)
	for _, pin := range platformPins(f.descriptor) {
		t.Run(pin.Path, func(t *testing.T) {
			f := platformFixtureCPU(t)
			v := f.facts.files[pin.Path]
			v.sha256 = strings.Repeat("9", 64)
			f.facts.files[pin.Path] = v
			if _, err := newRootScopedPlatformStrategy(context.Background(), f.descriptor, f.clock, f.facts); err == nil {
				t.Fatal("hash drift accepted")
			}
		})
	}
}

func TestRootScopedPlatformOwnerInstallationHomeFirmlinksAndSharedRoles(t *testing.T) {
	f := platformFixtureCPU(t)
	home := "/Users/owner"
	f.policy.Home = home
	f.policy.Snapshot.Participant.Grant.Workspaces[0].Root = home
	f.policy.Snapshot.Approval.Workspaces[0].Root = home
	f.original.Root, f.original.Cwd, f.original.Write = home, home, true
	f.original.Confinement = nil
	f.original.Environment = seatbeltEnvironment(f.policy, true)
	var err error
	f.original, err = (&Seatbelt{selection: f.policy}).bind(f.original)
	if err != nil {
		t.Fatal(err)
	}
	f.facts.directories[home] = platformDirectoryFacts{home, "apfs", "/System/Volumes/Data", f.original.RootIdentity, true, false, ""}
	s, q, deadline := f.qualify(t)
	if err := q.ValidateBound(context.Background(), f.original, s.WrappedCommand(), deadline); err != nil {
		t.Fatal("owner-owned HOME/Farol installation refused", err)
	}
	// Two attested roles may share one exact image; mismatching hashes refuse.
	g := platformFixtureCPU(t)
	g.descriptor.Executables = append(g.descriptor.Executables, g.descriptor.Backend)
	g.policy.Executables = append(g.policy.Executables, g.descriptor.Backend)
	g.policy.ProtectedImages = nil
	g.original.Environment = seatbeltEnvironment(g.policy, g.original.Write)
	g.original.Confinement = nil
	g.original, err = (&Seatbelt{selection: g.policy}).bind(g.original)
	if err != nil {
		t.Fatal(err)
	}
	g.qualify(t)
	// Also accepted with root-owned images, without changing system import rules.
	for path, v := range f.facts.files {
		v.uid = 0
		f.facts.files[path] = v
	}
	f.qualify(t) // A fresh trusted constructor accepts the alternate system-owned class.
}

func TestRootScopedPlatformSelectionRequiresExactPolicyImages(t *testing.T) {
	cases := map[string]func(*platformFixture){
		"legacy":                func(f *platformFixture) { f.policy.FilePolicy = authority.LegacyProtectedFiles },
		"network":               func(f *platformFixture) { f.policy.Network = authority.ApprovedNetwork },
		"exec-pin":              func(f *platformFixture) { f.policy.Executables[0].SHA256 = strings.Repeat("9", 64) },
		"mechanism":             func(f *platformFixture) { f.policy.MechanismSHA256 = strings.Repeat("9", 64) },
		"missing-protection":    func(f *platformFixture) { f.policy.ProtectedImages = nil },
		"mismatched-protection": func(f *platformFixture) { f.policy.ProtectedImages[0].SHA256 = strings.Repeat("9", 64) },
		"unsealed":              func(f *platformFixture) { f.original.Confinement = nil },
		"no-binding":            func(f *platformFixture) { f.original.Binding = nil },
		"invalid-utf8":          func(f *platformFixture) { f.original.Args = []string{string([]byte{255})} },
		"environment":           func(f *platformFixture) { f.original.Environment[0] = "PATH=/ambient" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := platformFixtureCPU(t)
			strategy := f.strategy(t)
			change(&f)
			if _, err := strategy.Select(context.Background(), f.policy, f.original); err == nil {
				t.Fatal("changed selection accepted")
			}
		})
	}
}

func TestRootScopedPlatformImmutableSelectionAndInvocation(t *testing.T) {
	f := platformFixtureCPU(t)
	s, q, deadline := f.qualify(t)
	original := copyCommand(f.original)
	wrapped := s.WrappedCommand()
	binding := s.Binding()
	f.descriptor.Imports[0].SHA256 = strings.Repeat("9", 64)
	f.descriptor.Executables[0].Path = "/changed"
	f.policy.Executables[0].Path = "/changed"
	f.policy.ProtectedImages[0].Path = "/changed"
	f.policy.Snapshot.Participant.Grant.Workspaces[0].Root = "/changed"
	f.policy.Snapshot.Approval.Workspaces[0].Root = "/changed"
	f.original.Binding.SessionID = "changed"
	f.original.Confinement.ProfileSHA256 = strings.Repeat("9", 64)
	f.original.Environment[0] = "PATH=/changed"
	view := s.WrappedCommand()
	view.Args[0] = "changed"
	view.Input = append(view.Input, '!')
	view.Binding.SessionID = "changed"
	view.Confinement.ProfileSHA256 = strings.Repeat("9", 64)
	copied := *q
	if copied.frozen.digest == "" || s.Binding() != binding || binding.AssuranceID != RootScopedPlatformAssurance || !digestValue(binding.SupportSHA256) || !digestValue(binding.SelectionSHA256) {
		t.Fatal("missing immutable bindings")
	}
	if err := copied.ValidateBound(context.Background(), original, wrapped, deadline); err != nil {
		t.Fatal("caller mutation changed frozen selection", err)
	}
}

// Replacing a caller-owned exported wrapper must not replace the selected
// private strategy. This tests Go whole-value assignment, not just slice copies.
func TestRootScopedPlatformCallerCannotReplaceSelectedStrategy(t *testing.T) {
	f := platformFixtureCPU(t)
	strategy := f.strategy(t)
	selected, err := strategy.Select(context.Background(), f.policy, f.original)
	if err != nil {
		t.Fatal(err)
	}
	deadline := f.clock.value.Add(10 * time.Second)
	q, err := selected.BindInvocation(context.Background(), f.original, selected.WrappedCommand(), deadline)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := selected.WrappedCommand()
	copied := *q
	*strategy = RootScopedPlatformStrategy{}
	*selected = RootScopedPlatformSelection{}
	*q = RootScopedPlatformQualification{}
	if err := copied.ValidateBound(context.Background(), f.original, wrapped, deadline); err != nil {
		t.Fatal("caller replaced private selected strategy", err)
	}
}

func TestRootScopedPlatformRejectsEveryInvocationFieldAndWrappedArgument(t *testing.T) {
	changes := map[string]func(*Command){
		"workspace":      func(c *Command) { c.WorkspaceID = "foreign" },
		"root":           func(c *Command) { c.Root = "/foreign" },
		"cwd":            func(c *Command) { c.Cwd = c.Root },
		"device":         func(c *Command) { c.RootIdentity.Device = "2" },
		"inode":          func(c *Command) { c.RootIdentity.Inode += "changed" },
		"image":          func(c *Command) { c.Executable = "/another/image" },
		"image-sha":      func(c *Command) { c.ExecutableSHA256 = strings.Repeat("9", 64) },
		"argv":           func(c *Command) { c.Args = append(c.Args, "extra") },
		"env":            func(c *Command) { c.Environment[0] += "changed" },
		"stdin":          func(c *Command) { c.Input = append(c.Input, 0) },
		"write":          func(c *Command) { c.Write = !c.Write },
		"runtime":        func(c *Command) { c.Binding.RuntimeID = "foreign" },
		"session":        func(c *Command) { c.Binding.SessionID = "foreign" },
		"model":          func(c *Command) { c.Binding.ModelID = "foreign" },
		"admission":      func(c *Command) { c.Binding.AdmissionID = "foreign" },
		"no-binding":     func(c *Command) { c.Binding = nil },
		"profile":        func(c *Command) { c.Confinement.ProfileSHA256 = strings.Repeat("9", 64) },
		"mechanism":      func(c *Command) { c.Confinement.MechanismSHA256 = strings.Repeat("9", 64) },
		"no-confinement": func(c *Command) { c.Confinement = nil },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			f := platformFixtureCPU(t)
			s, q, deadline := f.qualify(t)
			original, wrapped := copyCommand(f.original), s.WrappedCommand()
			change(&original)
			if err := q.ValidateBound(context.Background(), original, wrapped, deadline); err == nil {
				t.Fatal("changed original accepted")
			}
			wrapped = s.WrappedCommand()
			change(&wrapped)
			if err := q.Qualify(context.Background(), wrapped); err == nil {
				t.Fatal("changed wrapper accepted")
			}
		})
	}
	f := platformFixtureCPU(t)
	s, q, _ := f.qualify(t)
	for i := range s.WrappedCommand().Args {
		c := s.WrappedCommand()
		c.Args[i] += "changed"
		if q.Qualify(context.Background(), c) == nil {
			t.Fatalf("changed generated arg %d accepted", i)
		}
	}
	if q.Qualify(context.Background(), f.original) == nil {
		t.Fatal("plain-shell fallback accepted")
	}
}

func TestRootScopedPlatformProcessBudgetRetainsOriginalDeadline(t *testing.T) {
	f := platformFixtureCPU(t)
	s := f.selectCommand(t)
	deadline := f.clock.value.Add(authority.ProcessExecutionLifetime)
	q, err := s.BindInvocation(context.Background(), f.original, s.WrappedCommand(), deadline)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.value = f.clock.value.Add(30 * time.Second)
	if err := q.ValidateBound(context.Background(), f.original, s.WrappedCommand(), deadline); err != nil {
		t.Fatal(err)
	}
	if err := q.ValidateBound(context.Background(), f.original, s.WrappedCommand(), deadline.Add(time.Second)); err == nil {
		t.Fatal("progress renewed original process budget")
	}
	f.clock.value = deadline
	if err := q.ValidateBound(context.Background(), f.original, s.WrappedCommand(), deadline); err == nil {
		t.Fatal("process admitted at original deadline")
	}
}

func TestRootScopedPlatformDeadlineFixedAcrossCopiesAndRefusals(t *testing.T) {
	f := platformFixtureCPU(t)
	s, q, deadline := f.qualify(t)
	copySelection := *s
	copyQ := *q
	for _, changed := range []time.Time{deadline.Add(time.Nanosecond), deadline.Add(-time.Nanosecond), time.Time{}} {
		if _, err := copySelection.BindInvocation(context.Background(), f.original, s.WrappedCommand(), changed); err == nil {
			t.Fatal("selection deadline changed")
		}
		if copyQ.ValidateBound(context.Background(), f.original, s.WrappedCommand(), changed) == nil {
			t.Fatal("qualified deadline changed")
		}
	}
	f.clock.value = deadline
	if q.Qualify(context.Background(), s.WrappedCommand()) == nil {
		t.Fatal("expired invocation accepted")
	}
	for _, delta := range []time.Duration{-time.Second, 0, authority.ProcessExecutionLifetime + time.Millisecond} {
		g := platformFixtureCPU(t)
		selected := g.selectCommand(t)
		if _, err := selected.BindInvocation(context.Background(), g.original, selected.WrappedCommand(), g.clock.value.Add(delta)); err == nil {
			t.Fatal("invalid original deadline accepted")
		}
		if _, err := selected.BindInvocation(context.Background(), g.original, selected.WrappedCommand(), g.clock.value.Add(10*time.Second)); err == nil {
			t.Fatal("refused binding renewed")
		}
	}
}

func TestRootScopedPlatformRevalidatesDriftAndDirectoryClass(t *testing.T) {
	cases := map[string]func(platformFixture){
		"replacement-same-bytes": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.identity.Inode = "replacement"
			f.facts.files[p] = v
		},
		"mode-drift": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.mode = 0555
			f.facts.files[p] = v
		},
		"owner-drift": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.uid = 0
			f.facts.files[p] = v
		},
		"effective-owner": func(f platformFixture) { f.facts.owner++ },
		"OS-update":       func(f platformFixture) { f.facts.actual.build = "25B124" },
		"backend-bytes": func(f platformFixture) {
			p := f.descriptor.Backend.Path
			v := f.facts.files[p]
			v.sha256 = strings.Repeat("9", 64)
			f.facts.files[p] = v
		},
		"missing": func(f platformFixture) { delete(f.facts.directories, f.original.Root) },
		"remote": func(f platformFixture) {
			v := f.facts.directories[f.original.Root]
			v.local = false
			f.facts.directories[f.original.Root] = v
		},
		"unknown-fs": func(f platformFixture) {
			v := f.facts.directories[f.original.Root]
			v.filesystem = "nfs"
			f.facts.directories[f.original.Root] = v
		},
		"nested-mount": func(f platformFixture) {
			v := f.facts.directories[f.original.Root]
			v.nested = true
			f.facts.directories[f.original.Root] = v
		},
		"mount-drift": func(f platformFixture) {
			v := f.facts.directories[f.original.Cwd]
			v.mount = "/another/mount"
			f.facts.directories[f.original.Cwd] = v
		},
		"device-drift": func(f platformFixture) {
			v := f.facts.directories[f.original.Cwd]
			v.identity.Device = "2"
			f.facts.directories[f.original.Cwd] = v
		},
		"scope-inode-drift": func(f platformFixture) {
			v := f.facts.directories[f.original.Cwd]
			v.identity.Inode = "replacement"
			f.facts.directories[f.original.Cwd] = v
		},
		"scratch-inode-drift": func(f platformFixture) {
			v := f.facts.directories[f.policy.Scratch]
			v.identity.Inode = "replacement"
			f.facts.directories[f.policy.Scratch] = v
		},
		"root-inode-drift": func(f platformFixture) {
			v := f.facts.directories[f.original.Root]
			v.identity.Inode = "replacement"
			f.facts.directories[f.original.Root] = v
		},
		"unknown": func(f platformFixture) { f.facts.err = errors.New("unknown fact") },
		"expiry-during-inspection": func(f platformFixture) {
			f.facts.afterFile = func() { f.clock.value = f.clock.value.Add(15 * time.Second) }
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := platformFixtureCPU(t)
			s, q, _ := f.qualify(t)
			change(f)
			if q.Qualify(context.Background(), s.WrappedCommand()) == nil {
				t.Fatal("drift or unknown accepted")
			}
		})
	}
	f := platformFixtureCPU(t)
	s, q, _ := f.qualify(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if q.Qualify(ctx, s.WrappedCommand()) == nil || q.Qualify(nil, s.WrappedCommand()) == nil {
		t.Fatal("invalid context accepted")
	}
	var zero RootScopedPlatformQualification
	if zero.Qualify(context.Background(), s.WrappedCommand()) == nil {
		t.Fatal("empty proof accepted")
	}
	nilClock := platformFixtureCPU(t)
	if _, err := newRootScopedPlatformStrategy(context.Background(), nilClock.descriptor, nil, nilClock.facts); err == nil {
		t.Fatal("nil clock accepted")
	}
}

func TestRootScopedPlatformSystemRmHardlinkBoundary(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		uid   uint32
		links uint64
		want  bool
	}{
		{"system-rm-pair", "/bin/rm", 0, 2, true},
		{"system-readlink-pair", "/usr/bin/readlink", 0, 2, true},
		{"system-readlink-extra", "/usr/bin/readlink", 0, 3, false},
		{"owner-readlink-pair", "/usr/bin/readlink", 501, 2, false},
		{"unselected-stat", "/usr/bin/stat", 0, 2, false},
		{"system-single", "/bin/rm", 0, 1, true},
		{"extra-alias", "/bin/rm", 0, 3, false},
		{"owner-linked", "/bin/rm", 501, 2, false},
		{"other-system", "/bin/bash", 0, 2, false},
		{"owner-alias", "/Users/owner/rm", 0, 2, false},
		{"unlinked", "/bin/rm", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := platformExecutableLinksAllowed(tc.path, tc.uid, tc.links); got != tc.want {
				t.Fatal("unexpected link admission", got)
			}
		})
	}
	f := platformFixtureCPU(t)
	rm := ExecutablePin{"/bin/rm", strings.Repeat("b", 64)}
	f.descriptor.Executables = append(f.descriptor.Executables, rm)
	f.facts.files[rm.Path] = platformFileFacts{
		identity: authority.RootIdentity{
			Device: "1",
			Inode:  "rm",
		},
		size:   4096,
		path:   rm.Path,
		sha256: rm.SHA256,
		mode:   0555,
		uid:    0,
		links:  2,
	}
	s, err := newRootScopedPlatformStrategy(context.Background(), f.descriptor, f.clock, f.facts)
	if err != nil {
		t.Fatal("pinned system pair refused", err)
	}
	changed := f.facts.files[rm.Path]
	changed.links = 1
	f.facts.files[rm.Path] = changed
	if s.inspect(context.Background()) == nil {
		t.Fatal("link count drift accepted")
	}
}

// Path-bound approval: no saved pair pins cwd or secondary scope roots, so a
// directory replaced on the same device between selection and the original
// invocation must refuse instead of being adopted by both measurements.
func TestRootScopedPlatformInvocationRefusesDirectoryReplacedAfterSelection(t *testing.T) {
	for _, name := range []string{"cwd", "scratch", "root"} {
		t.Run(name, func(t *testing.T) {
			f := platformFixtureCPU(t)
			s := f.selectCommand(t)
			path := map[string]string{
				"cwd":     f.original.Cwd,
				"scratch": f.policy.Scratch,
				"root":    f.original.Root,
			}[name]
			v := f.facts.directories[path]
			v.identity.Inode = "replacement"
			f.facts.directories[path] = v
			if _, err := s.BindInvocation(context.Background(), f.original, s.WrappedCommand(), f.clock.value.Add(10*time.Second)); err == nil {
				t.Fatal("directory replaced after selection was adopted")
			}
		})
	}
}

// Pure synthetic policy/seal/launch construction. No filesystem or dispatch.
func TestRootBindingsRefuseConflictingEffectiveOverlaps(t *testing.T) {
	for _, ownerRead := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			for _, secondary := range []string{"/approved/work/project/toolchain", "/APPROVED/WORK/PROJECT/toolchain", "/approved/wórk/project/toolchain", "/approved/work", "/approved/work/project"} {
				s, c := rootScopedFixture(t)
				c.Write = true
				c.Environment = seatbeltEnvironment(s, true)
				addRootScope(&s, "secondary", secondary, authority.WriteAccess)
				if ownerRead {
					s.Snapshot.Approval.Workspaces[1].Access = authority.ReadAccess
				} else {
					s.Snapshot.Participant.Grant.Workspaces[1].Access = authority.ReadAccess
				}
				if reverse {
					w := s.Snapshot.Participant.Grant.Workspaces
					w[0], w[1] = w[1], w[0]
				}
				plan, err := compileSeatbelt(s, c)
				var failure *domain.NativeFailure
				if plan != nil || !errors.As(err, &failure) || failure.Unknown {
					t.Fatalf("conflict accepted: %s ownerRead=%v reverse=%v: %v", secondary, ownerRead, reverse, err)
				}
				// Sensitivity control: narrowing every scope to read makes it coherent.
				c.Write = false
				c.Environment = seatbeltEnvironment(s, false)
				if _, err := compileSeatbelt(s, c); err != nil {
					t.Fatal("globally read-only overlap refused", err)
				}
			}
		}
	}
	// Ordinary same-access overlap and segment siblings retain their grants.
	for _, path := range []string{"/approved/work/project/toolchain", "/approved/work/projects"} {
		s, c := rootScopedFixture(t)
		c.Write = true
		c.Environment = seatbeltEnvironment(s, true)
		addRootScope(&s, "secondary", path, authority.WriteAccess)
		if path == "/approved/work/projects" {
			s.Snapshot.Approval.Workspaces[1].Access = authority.ReadAccess
		}
		if _, err := compileSeatbelt(s, c); err != nil {
			t.Fatal("nonconflicting roots refused", err)
		}
	}
}

func TestRootBindingsEverySecondaryIdentityAndAncestorAreSealed(t *testing.T) {
	s, c := rootScopedFixture(t)
	addRootScope(&s, "git-common", "/approved/git", authority.WriteAccess)
	addRootScope(&s, "toolchain", "/approved/tools", authority.ReadAccess)
	s.Snapshot.Participant.Grant.Workspaces[1].Root += "/common"
	s.Snapshot.Participant.Grant.Workspaces[2].Root += "/bin"
	evidence := &confinementEvidenceDouble{}
	selected, err := NewSeatbelt(s, evidence)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := NewPrepared(c, selected, &testClock{})
	if err != nil {
		t.Fatal(err)
	}
	launch, err := selectedLaunch(selected, prepared.command)
	if err != nil {
		t.Fatal(err)
	}
	expected := []rootScopeBinding{
		{"work", c.Root, "/approved/work/project", c.RootIdentity, authority.ReadAccess},
		{"git-common", "/approved/git", "/approved/git/common", authority.RootIdentity{
			Device: "1",
			Inode:  "29",
		}, authority.ReadAccess},
		{"toolchain", "/approved/tools", "/approved/tools/bin", authority.RootIdentity{
			Device: "1",
			Inode:  "29",
		}, authority.ReadAccess},
	}
	if !reflect.DeepEqual(launch.roots, expected) {
		t.Fatalf("lost physical or effective bindings: %+v", launch.roots)
	}
	if !prepared.MatchesPolicy(s.Snapshot) {
		t.Fatal("identical policy refused")
	}
	for _, index := range []int{1, 2} {
		for _, field := range []string{"device", "inode", "ancestor"} {
			p, a := s.Snapshot.Participant.Clone(), s.Snapshot.Approval.Clone()
			snapshot := authority.Snapshot{
				Participant: &p,
				Approval:    &a,
			}
			switch field {
			case "device":
				a.Workspaces[index].RootIdentity.Device = "7"
			case "inode":
				a.Workspaces[index].RootIdentity.Inode = "31"
			case "ancestor":
				a.Workspaces[index].Root = "/approved"
			}
			nextSelection := s
			nextSelection.Snapshot = snapshot
			next, err := NewSeatbelt(nextSelection, evidence)
			if err != nil {
				t.Fatal(err)
			}
			nextPrepared, err := NewPrepared(c, next, &testClock{})
			if err != nil || nextPrepared.Seal().Digest == prepared.Seal().Digest {
				t.Fatalf("secondary %d %s not sealed: %v", index, field, err)
			}
			if prepared.MatchesPolicy(snapshot) {
				t.Fatalf("late secondary %d %s change accepted", index, field)
			}
			if _, err := selectedLaunch(next, prepared.command); err == nil {
				t.Fatal("old sealed command rebound to changed secondary root")
			}
		}
	}
	// Constructor and launch own value copies, not caller-mutable bindings.
	s.Snapshot.Approval.Workspaces[1].RootIdentity.Inode = "mutated"
	s.Snapshot.Participant.Grant.Workspaces[2].Root = "/wider"
	launch.roots[1].RootIdentity.Inode = "mutated-launch"
	again, err := selectedLaunch(selected, prepared.command)
	if err != nil || !reflect.DeepEqual(again.roots, expected) || evidence.calls != 0 || prepared.attempted {
		t.Fatal("binding alias or construction effects", err)
	}
}

// Policy/compiler tests only. No command, Seatbelt, native qualification,
// permission UI, live provider or filesystem object is exercised here.
func rootScopedFixture(t *testing.T) (SeatbeltSelection, Command) {
	t.Helper()
	_, selection, command, _ := confinementFixture(t)
	selection.FilePolicy = authority.RootScopedFiles
	selection.Snapshot.Participant.Grant.FilePolicy = authority.RootScopedFiles
	selection.Snapshot.Approval.FilePolicy = authority.RootScopedFiles
	selection.Git = RootScopedGit
	command.Environment = seatbeltEnvironment(selection, command.Write)
	return selection, command
}

func addRootScope(s *SeatbeltSelection, id, root string, access authority.Access) {
	s.Snapshot.Participant.Grant.Workspaces = append(s.Snapshot.Participant.Grant.Workspaces,
		authority.Scope{
			WorkspaceID: id,
			Root:        root,
			Mode:        authority.Subtree,
			Access:      access,
		})
	s.Snapshot.Approval.Workspaces = append(s.Snapshot.Approval.Workspaces,
		authority.ApprovedWorkspace{
			WorkspaceID:   id,
			Root:          root,
			Access:        access,
			ShellVerified: true,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "29",
			},
		})
}

func TestRootScopedSeatbeltHasNoImplicitCredentialOrGitNames(t *testing.T) {
	s, command := rootScopedFixture(t)
	plan, err := compileSeatbelt(s, command)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{".env", ".ssh", ".aws", "Keychains", "credential", "[.]git"} {
		if strings.Contains(plan.source, forbidden) {
			t.Fatalf("implicit name policy retained: %s", forbidden)
		}
		for _, arg := range plan.arguments {
			if strings.Contains(arg, forbidden) {
				t.Fatalf("implicit name argument retained: %s", forbidden)
			}
		}
	}
	if !hasParameterRule(plan, "allow file-read*", "subpath", "/approved/work/project") ||
		!hasParameterRule(plan, "allow process-exec", "subpath", "/approved/work/project") ||
		!strings.Contains(plan.source, "(deny network*)") || !strings.Contains(plan.source, "file-write-unlink") {
		t.Fatal("missing actual root/network/kernel-boundary policy")
	}
	if hasParameterRule(plan, "allow file-read*", "subpath", s.Home) ||
		hasParameterRule(plan, "allow file-write*", "subpath", command.Root) {
		t.Fatal("HOME environment or parent path granted ambient authority")
	}
	for _, value := range []string{"HOME=" + s.Home, "LANG=C", "LC_ALL=C"} {
		if !slices.Contains(command.Environment, value) {
			t.Fatalf("missing explicit environment %q", value)
		}
	}
	for _, value := range command.Environment {
		if strings.HasPrefix(value, "GIT_CONFIG_") && value != "GIT_CONFIG_GLOBAL=/dev/null" || strings.HasPrefix(value, "NODE_OPTIONS=") || strings.HasPrefix(value, "DYLD_") {
			t.Fatalf("hidden Git override or ambient loader option: %q", value)
		}
	}
}

func TestRootScopedGitUserSettingsRequireApprovalAndStayReadOnly(t *testing.T) {
	var digests []string
	for _, approved := range []bool{false, true} {
		s, command := rootScopedFixture(t)
		s.Snapshot.Approval.Workspaces[0].GitHistoryApproved = approved
		s.UserGitSettings = approved
		command.Environment = seatbeltEnvironment(s, command.Write)
		plan, err := compileSeatbelt(s, command)
		if err != nil {
			t.Fatal(err)
		}
		digests = append(digests, plan.digest)
		for _, relative := range []string{"/.gitconfig", "/.config/git/config", "/.config/git/ignore", "/.config/git/attributes"} {
			if hasParameterRule(plan, "allow file-read*", "literal", s.Home+relative) != approved || hasParameterRule(plan, "allow file-write*", "literal", s.Home+relative) {
				t.Fatal("user Git settings permission widened or missing", relative)
			}
		}
		if hasParameterRule(plan, "allow file-read*", "subpath", s.Home) || hasParameterRule(plan, "allow file-read*", "subpath", s.Home+"/.config/git") {
			t.Fatal("literal Git approval widened to a directory")
		}
		if slices.Contains(command.Environment, "GIT_CONFIG_GLOBAL=/dev/null") == approved || slices.Contains(command.Environment, "XDG_CONFIG_HOME="+s.Scratch) == approved {
			t.Fatal("unapproved global settings were not disabled explicitly")
		}
		if approved {
			s.Snapshot.Approval.Workspaces[0].GitHistoryApproved = false
			if _, err := compileSeatbelt(s, command); err == nil {
				t.Fatal("stale Git settings selection survived approval withdrawal")
			}
		}
	}
	if digests[0] == digests[1] {
		t.Fatal("Git settings policy was absent from confinement digest")
	}
}

func TestRootScopedSeatbeltAllowsOnlyRuntimeSizingAndUnameSysctls(t *testing.T) {
	s, command := rootScopedFixture(t)
	plan, err := compileSeatbelt(s, command)
	if err != nil {
		t.Fatal(err)
	}
	const sizing = `(allow sysctl-read (sysctl-name "hw.pagesize_compat") (sysctl-name "hw.ncpu"))`
	if !strings.Contains(plan.source, sizing) || strings.Count(plan.source, "(allow sysctl-read ") != 2 ||
		strings.Count(plan.source, "(sysctl-name ") != 7 || strings.Contains(plan.source, "sysctl-write") {
		t.Fatal("runtime sizing/uname reads missing or broader sysctl permission emitted")
	}
	for _, name := range []string{"kern.ostype", "kern.hostname", "kern.osrelease", "kern.version", "hw.machine"} {
		if strings.Count(plan.source, `(sysctl-name "`+name+`")`) != 1 {
			t.Fatal("missing exact uname read", name)
		}
	}
	_, legacy, legacyCommand, _ := confinementFixture(t)
	old, err := compileSeatbelt(legacy, legacyCommand)
	if err != nil || strings.Contains(old.source, "sysctl") {
		t.Fatal("root-scoped runtime policy changed the retained legacy profile", err)
	}
}

func TestRootScopedSeatbeltHonorsExplicitWholeHomeRatherThanFilenameHeuristics(t *testing.T) {
	for _, root := range []string{"/owner/home", "/owner/home/.ssh", "/approved/work/.env.private"} {
		t.Run(root, func(t *testing.T) {
			s, c := rootScopedFixture(t)
			s.Snapshot.Approval.Workspaces[0].Root = root
			s.Snapshot.Participant.Grant.Workspaces[0].Root = root
			c.Root, c.Cwd = root, root
			plan, err := compileSeatbelt(s, c)
			if err != nil || !hasParameterRule(plan, "allow file-read*", "subpath", root) {
				t.Fatal("approved root replaced by implicit filename classification", err)
			}
		})
	}
}

func TestRootScopedSeatbeltUsesOnlyCurrentGrantedAdditionalRoots(t *testing.T) {
	s, c := rootScopedFixture(t)
	addRootScope(&s, "git-common", "/approved/common.git", authority.WriteAccess)
	addRootScope(&s, "toolchain", "/opt/approved-toolchain", authority.ReadAccess)
	c.Write = true
	c.Environment = seatbeltEnvironment(s, true)
	plan, err := compileSeatbelt(s, c)
	if err != nil {
		t.Fatal(err)
	}
	if !hasParameterRule(plan, "allow file-write*", "subpath", "/approved/common.git") ||
		!hasParameterRule(plan, "allow process-exec", "subpath", "/opt/approved-toolchain") ||
		hasParameterRule(plan, "allow file-write*", "subpath", "/opt/approved-toolchain") {
		t.Fatal("additional roots widened, omitted, or lost access distinction")
	}
	c.Write = false
	c.Environment = seatbeltEnvironment(s, false)
	readOnly, err := compileSeatbelt(s, c)
	if err != nil || hasParameterRule(readOnly, "allow file-write*", "subpath", "/approved/common.git") {
		t.Fatal("read-only invocation retained secondary write access", err)
	}
	// A discovered .git path does not grant access; it is not read by this mode.
	s.Snapshot.Approval.Workspaces[0].GitMetadata = &authority.GitMetadata{
		GitDirectory:    "/unapproved/git",
		CommonDirectory: "/unapproved/common",
	}
	withoutImplicitGit, err := compileSeatbelt(s, c)
	if err != nil || withoutImplicitGit.digest != readOnly.digest {
		t.Fatal("Git discovery manufactured access or changed the selected profile", err)
	}
}

func TestRootScopedSeatbeltRequiresBothNetworkApprovalsAndCapability(t *testing.T) {
	s, c := rootScopedFixture(t)
	s.Network = authority.ApprovedNetwork
	if _, err := compileSeatbelt(s, c); err == nil {
		t.Fatal("request alone granted network")
	}
	s.Snapshot.Participant.Grant.Network = authority.ApprovedNetwork
	s.Snapshot.Participant.Grant.Capabilities = append(s.Snapshot.Participant.Grant.Capabilities, authority.NetworkUse)
	if _, err := compileSeatbelt(s, c); err == nil {
		t.Fatal("task widened owner network scope")
	}
	s.Snapshot.Approval.Network = authority.ApprovedNetwork
	s.Snapshot.Approval.Capabilities = append(s.Snapshot.Approval.Capabilities, authority.NetworkUse)
	plan, err := compileSeatbelt(s, c)
	if err != nil || !strings.Contains(plan.source, "(allow network*)") || strings.Contains(plan.source, "(deny network*)") {
		t.Fatal("joint explicit network selection missing", err)
	}
	s.Snapshot.Approval.Capabilities = []authority.Capability{authority.Shell}
	if _, err := compileSeatbelt(s, c); err == nil {
		t.Fatal("network without current owner capability")
	}
}

func TestRootScopedSeatbeltRefusesOldRestrictionsAndMalformedAuthority(t *testing.T) {
	cases := map[string]func(*SeatbeltSelection, *Command){
		"unknown-file-policy":  func(s *SeatbeltSelection, _ *Command) { s.FilePolicy = "all-access" },
		"legacy-git-selection": func(s *SeatbeltSelection, _ *Command) { s.Git = WorkspaceGit },
		"owner-exclusion": func(s *SeatbeltSelection, _ *Command) {
			s.Snapshot.Approval.ExcludedPaths = []authority.Exclusion{{
				WorkspaceID: "work",
				Path:        "/approved/work/project/private",
			}}
		},
		"task-exclusion": func(s *SeatbeltSelection, _ *Command) {
			s.Snapshot.Participant.Grant.ExcludedPaths = []authority.Exclusion{{
				WorkspaceID: "work",
				Path:        "/approved/work/project/private",
			}}
		},
		"cross-workspace-exclusion": func(s *SeatbeltSelection, _ *Command) {
			addRootScope(s, "home", "/owner/home", authority.WriteAccess)
			s.Snapshot.Approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "other", Path: "/owner/home/private"}}
		},
		"extra-unapproved-root": func(s *SeatbeltSelection, _ *Command) {
			s.Snapshot.Participant.Grant.Workspaces = append(s.Snapshot.Participant.Grant.Workspaces, authority.Scope{
				WorkspaceID: "foreign",
				Root:        "/foreign",
				Mode:        authority.Subtree,
				Access:      authority.WriteAccess,
			})
		},
		"duplicate-task-root": func(s *SeatbeltSelection, _ *Command) {
			s.Snapshot.Participant.Grant.Workspaces = append(s.Snapshot.Participant.Grant.Workspaces, s.Snapshot.Participant.Grant.Workspaces[0])
		},
		"duplicate-owner-root": func(s *SeatbeltSelection, _ *Command) {
			s.Snapshot.Approval.Workspaces = append(s.Snapshot.Approval.Workspaces, s.Snapshot.Approval.Workspaces[0])
		},
		"unverified-secondary-root": func(s *SeatbeltSelection, _ *Command) {
			addRootScope(s, "secondary", "/secondary", authority.WriteAccess)
			s.Snapshot.Approval.Workspaces[1].ShellVerified = false
		},
		"secondary-scope-escape": func(s *SeatbeltSelection, _ *Command) {
			addRootScope(s, "secondary", "/secondary", authority.WriteAccess)
			s.Snapshot.Participant.Grant.Workspaces[1].Root = "/"
		},
		"secondary-exact-files": func(s *SeatbeltSelection, _ *Command) {
			addRootScope(s, "secondary", "/secondary", authority.WriteAccess)
			s.Snapshot.Participant.Grant.Workspaces[1].Mode = authority.Exact
		},
		"secondary-missing-identity": func(s *SeatbeltSelection, _ *Command) {
			addRootScope(s, "secondary", "/secondary", authority.WriteAccess)
			s.Snapshot.Approval.Workspaces[1].RootIdentity.Inode = ""
		},
		"readonly-owner": func(s *SeatbeltSelection, c *Command) {
			c.Write = true
			c.Environment = seatbeltEnvironment(*s, true)
			s.Snapshot.Approval.Workspaces[0].Access = authority.ReadAccess
		},
		"no-command-capability": func(s *SeatbeltSelection, _ *Command) { s.Snapshot.Participant.Grant.Capabilities = nil },
		"generation-change":     func(s *SeatbeltSelection, _ *Command) { s.Snapshot.Approval.Generation++ },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s, c := rootScopedFixture(t)
			change(&s, &c)
			if _, err := compileSeatbelt(s, c); err == nil {
				t.Fatal("invalid or widened authority accepted")
			}
		})
	}
}

func TestRootScopedSeatbeltModeIsSealedAndDoesNotMutateExistingGrants(t *testing.T) {
	s, c := rootScopedFixture(t)
	evidence := &confinementEvidenceDouble{}
	selected, err := NewSeatbelt(s, evidence)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := compileSeatbelt(selected.selection, c)
	if err != nil {
		t.Fatal(err)
	}
	s.Snapshot.Participant.Grant.Workspaces[0].Root = "/wider"
	again, err := compileSeatbelt(selected.selection, c)
	if err != nil || again.digest != plan.digest || evidence.calls != 0 {
		t.Fatal("constructor retained mutable grant or invoked native evidence", err)
	}
	legacy := selected.selection
	legacy.FilePolicy, legacy.Git = authority.LegacyProtectedFiles, DenyGit
	p := legacy.Snapshot.Participant.Clone()
	a := legacy.Snapshot.Approval.Clone()
	p.Grant.FilePolicy, a.FilePolicy = authority.LegacyProtectedFiles, authority.LegacyProtectedFiles
	legacy.Snapshot.Participant, legacy.Snapshot.Approval = &p, &a
	c.Environment = seatbeltEnvironment(legacy, false)
	legacyPlan, err := compileSeatbelt(legacy, c)
	if err != nil || legacyPlan.digest == plan.digest {
		t.Fatal("distinct policy did not change reservation seal", err)
	}
}

func TestRootScopedSeatbeltRequiresCapturedOwnerFilePolicy(t *testing.T) {
	for _, mismatch := range []string{"owner", "task", "selection"} {
		s, c := rootScopedFixture(t)
		switch mismatch {
		case "owner":
			s.Snapshot.Approval.FilePolicy = authority.LegacyProtectedFiles
		case "task":
			s.Snapshot.Participant.Grant.FilePolicy = authority.LegacyProtectedFiles
		case "selection":
			s.FilePolicy, s.Git = authority.LegacyProtectedFiles, DenyGit
			c.Environment = seatbeltEnvironment(s, c.Write)
		}
		if _, err := compileSeatbelt(s, c); err == nil {
			t.Fatal("compiler reinterpreted captured authority", mismatch)
		}
	}
}

func TestRootScopedGitSystemConfigChecksGrantNoContents(t *testing.T) {
	s, command := rootScopedFixture(t)
	plan, err := compileSeatbelt(s, command)
	if err != nil {
		t.Fatal(err)
	}
	const metadata = `(allow file-read-metadata file-test-existence (literal "/etc") (literal "/private/etc") (literal "/etc/gitconfig") (literal "/private/etc/gitconfig"))`
	if !strings.Contains(plan.source, metadata) {
		t.Fatal("optional system config cannot be inspected for absence")
	}
	for _, line := range strings.Split(plan.source, "\n") {
		if strings.Contains(line, "/etc") && line != metadata {
			t.Fatal("system config received another filesystem grant", line)
		}
	}
	// The compatibility profile continues to suppress global/system config; it
	// cannot silently acquire even the new metadata/existence exception.
	_, legacy, legacyCommand, _ := confinementFixture(t)
	old, err := compileSeatbelt(legacy, legacyCommand)
	if err != nil || strings.Contains(old.source, "gitconfig") {
		t.Fatal("legacy policy changed", err)
	}
}

func TestRootScopedShSelectorMetadataRequiresSelectedShell(t *testing.T) {
	s, command := rootScopedFixture(t)
	const metadata = `(allow file-read-metadata file-test-existence (literal "/private") (literal "/private/var") (literal "/private/var/select") (literal "/private/var/select/sh"))`
	s.Executables = append(s.Executables, ExecutablePin{"/bin/sh", strings.Repeat("d", 64)})
	command.Environment = seatbeltEnvironment(s, command.Write)
	plan, err := compileSeatbelt(s, command)
	if err != nil || !strings.Contains(plan.source, metadata) {
		t.Fatal("selected sh cannot inspect selector", err)
	}
	for _, line := range strings.Split(plan.source, "\n") {
		if strings.Contains(line, "/private/var/select") && line != metadata {
			t.Fatal("selector received another grant", line)
		}
	}
	without := s
	without.Executables = without.Executables[:len(without.Executables)-1]
	withoutCommand := command
	withoutCommand.Environment = seatbeltEnvironment(without, command.Write)
	plain, err := compileSeatbelt(without, withoutCommand)
	if err != nil || strings.Contains(plain.source, "/private/var/select") {
		t.Fatal("unselected sh acquired selector metadata", err)
	}
	_, legacy, legacyCommand, _ := confinementFixture(t)
	old, err := compileSeatbelt(legacy, legacyCommand)
	if err != nil || strings.Contains(old.source, "/private/var/select") {
		t.Fatal("legacy policy changed", err)
	}
}

// WrappedCommand is a copy of the command that a selection wraps.
func (s *RootScopedPlatformSelection) WrappedCommand() Command {
	if s == nil || s.frozen == nil {
		return Command{}
	}
	return copyCommand(s.frozen.wrapped)
}
