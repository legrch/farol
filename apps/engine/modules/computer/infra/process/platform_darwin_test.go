//go:build darwin

package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestPlatformParentMode(t *testing.T) {
	for _, tc := range []struct {
		path     string
		uid, gid uint32
		mode     os.FileMode
		want     bool
	}{
		{"/Applications", 0, 80, 0775, true},
		{"/Applications", 0, 80, 0777, false},
		{"/Applications", 0, 80, 0757, false},
		{"/Applications", 0, 81, 0775, false},
		{"/Applications", 501, 80, 0775, false},
		{"/Library", 0, 80, 0775, false},
		{"/Users/owner/Applications", 0, 80, 0775, false},
		{"/Applications/Farol.app/Contents", 0, 80, 0775, false},
		{"/Applications/Farol.app/Contents", 501, 20, 0755, true},
	} {
		if got := platformParentMode(tc.path, tc.uid, tc.gid, tc.mode); got != tc.want {
			t.Errorf("%s %d:%d %#o: got %t, want %t", tc.path, tc.uid, tc.gid, tc.mode, got, tc.want)
		}
	}
}

// Disposable files only: the measurement opens read-only and runs nothing.
func TestMeasuredFileRefusesWritableParentsSymlinksAndBadSizes(t *testing.T) {
	// Every ancestor must be protected, which an inherited TMPDIR does not promise.
	caches, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(caches, "farol-measured-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "image")
	if err := os.WriteFile(path, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("payload"))
	facts, err := platformMeasuredFile(context.Background(), path, 1, 7)
	if err != nil || facts.path != path || facts.size != 7 || facts.sha256 != hex.EncodeToString(sum[:]) || facts.links != 1 || facts.uid != uint32(os.Geteuid()) {
		t.Fatal(facts, err)
	}
	for _, bounds := range [][2]int64{{8, 16}, {1, 6}} {
		if _, err := platformMeasuredFile(context.Background(), path, bounds[0], bounds[1]); err == nil {
			t.Fatal("size outside bounds accepted", bounds)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := platformMeasuredFile(context.Background(), link, 1, 7); err == nil {
		t.Fatal("symlink measured")
	}
	if err := os.Chmod(root, 0770); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0700)
	if parent, err := platformProtectedParent(path); err == nil {
		parent.Close()
		t.Fatal("group-writable parent accepted")
	}
}

// The test binary is not the engine. Resolve the packaged executable in its
// place, retaining every native measurement of the actual file and its parents.
type probe struct {
	nativePlatformFacts
	t       *testing.T
	support RootScopedPlatformSupport
}

func (p probe) backend(context.Context) (string, error) {
	path, err := filepath.EvalSymlinks(p.support.Backend.Path)
	if err != nil || path != p.support.Backend.Path {
		p.t.Fatalf("backend: expected %s, found %s (%v)", p.support.Backend.Path, path, err)
	}
	return path, nil
}

func (p probe) directory(ctx context.Context, path string) (platformDirectoryFacts, error) {
	d, err := p.nativePlatformFacts.directory(ctx, path)
	if err != nil || d.path != path || d.identity != p.support.ProtectedBundle.Identity || !d.local || d.nested || d.filesystem != "apfs" {
		p.t.Fatalf("observeBundle %s: expected local APFS without nested mounts, identity %+v, found %+v (%v)", path, p.support.ProtectedBundle.Identity, d, err)
	}
	return d, nil
}

func (p probe) platform(ctx context.Context) (platformFacts, error) {
	f, err := p.nativePlatformFacts.platform(ctx)
	want := platformFacts{p.support.OS, p.support.OSBuild, p.support.Architecture}
	if err != nil || f != want {
		p.t.Fatalf("platform %s: expected %+v, found %+v (%v)", p.support.Backend.Path, want, f, err)
	}
	return f, nil
}

func (p probe) file(ctx context.Context, path string) (platformFileFacts, error) {
	f, err := p.nativePlatformFacts.file(ctx, path)
	if err != nil {
		parent := "/"
		for _, part := range strings.Split(strings.TrimPrefix(filepath.Dir(path), "/"), "/") {
			parent = filepath.Join(parent, part)
			info, e := os.Lstat(parent)
			if e != nil {
				p.t.Fatalf("parent %s: expected readable directory, found %v", parent, e)
			}
			st := info.Sys().(*syscall.Stat_t)
			if !info.IsDir() || !platformParentMode(parent, st.Uid, st.Gid, info.Mode()) || st.Uid != 0 && st.Uid != p.effectiveUID() {
				p.t.Fatalf("platformProtectedParent %s for %s: expected directory uid 0 or %d without group or world write except group write on /Applications 0:80, found %d:%d mode %#o", parent, path, p.effectiveUID(), st.Uid, st.Gid, info.Mode().Perm())
			}
		}
		info, e := os.Lstat(path)
		p.t.Fatalf("platformMeasuredFile %s: expected protected physical regular file, found %v (%v)", path, info, e)
	}
	for _, pin := range platformPins(p.support) {
		if pin.Path == path && f.sha256 != pin.SHA256 {
			p.t.Fatalf("observe %s: expected SHA256 %s, found %s", path, pin.SHA256, f.sha256)
		}
	}
	return f, nil
}

func TestProbe(t *testing.T) {
	if os.Getenv("FAROL_PROBE") != "1" {
		t.Skip("explicit installed bundle inspection only")
	}
	const bundle = "/Applications/Farol.app"
	app := filepath.Join(bundle, "Contents/Resources/app")
	main := filepath.Join(app, "main.cjs")
	raw, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	// Read the single literal as data. Never load or execute the desktop code.
	match := regexp.MustCompile(`(?m)^\s*define_FAROL_GO_SHELL_default = (\{.*\});$`).FindSubmatch(raw)
	if match == nil {
		t.Fatalf("%s: expected shell declaration, found none", main)
	}
	literal := regexp.MustCompile(`([{,] *)([a-zA-Z0-9]+):`).ReplaceAll(match[1], []byte(`$1"$2":`))
	var declaration struct {
		Support struct {
			Core struct {
				Build  struct{ Platform struct{ GOOS, GOARCH string } }
				Binary ExecutablePin
			}
			Qualification        struct{ ReleaseID, SHA256, OSBuild, CompilerSHA256, Compiler, FilesystemClass, HostTrust string }
			Mechanism            ExecutablePin
			Imports, Executables []ExecutablePin
			HostRuntimePolicy    string
			GitRuntimeResources  *GitRuntimeResources
		}
	}
	if err := json.Unmarshal(literal, &declaration); err != nil {
		t.Fatal(err)
	}
	d := declaration.Support
	q := d.Qualification
	id, err := LiveRootIdentity(bundle)
	if err != nil {
		t.Fatalf("%s: expected live bundle identity, found %v", bundle, err)
	}
	s := RootScopedPlatformSupport{ReleaseID: q.ReleaseID, QualificationSHA256: q.SHA256, CompilerSHA256: q.CompilerSHA256,
		OS: d.Core.Build.Platform.GOOS, OSBuild: q.OSBuild, Architecture: d.Core.Build.Platform.GOARCH, Compiler: q.Compiler,
		FilesystemClass: q.FilesystemClass, HostTrust: q.HostTrust, Backend: ExecutablePin{filepath.Join(app, "farol-backend"), d.Core.Binary.SHA256},
		Mechanism: d.Mechanism, Imports: d.Imports, Executables: d.Executables, HostRuntimePolicy: d.HostRuntimePolicy, GitRuntimeResources: d.GitRuntimeResources,
		ProtectedBundle: &ProtectedBundle{Path: bundle, Identity: id}}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// New only checks the path and decimal form of the already held state
	// identity. Never open, stat or otherwise inspect a profile in this test.
	state := filepath.Join(home, "Library/Application Support/io.github.legrch.farol/farol-state/go-core/computer")
	if !profile.ValidPath(home) || !profile.ValidPath(state) {
		t.Fatalf("New: expected canonical home and state paths, found %q and %q", home, state)
	}
	bash := false
	for _, pin := range s.Executables {
		bash = bash || pin.Path == "/bin/bash"
	}
	if !bash || s.Architecture != "arm64" || !validPlatformSupport(s) {
		t.Fatalf("%s: expected valid arm64 support with bash, found %+v", main, s)
	}
	t.Logf("backend %s, bundle %s, state %s (path only)", s.Backend.Path, bundle, state)
	if _, err := newRootScopedPlatformStrategy(t.Context(), s, &testClock{}, probe{t: t, support: s}); err != nil {
		t.Fatalf("%s: expected stable qualified support, found %+v", main, err)
	}
}
