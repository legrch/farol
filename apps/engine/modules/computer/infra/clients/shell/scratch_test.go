//go:build darwin && farol_native_root_scoped

package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
)

// Explicit local filesystem test only. No child, lease, app profile, sandbox or
// release qualification. Remove only the original empty directory, even on failure.
// Production cannot infer this cleanup safety.
func TestNativeConnectorShellScratch(t *testing.T) {
	scratch, err := newScratch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fresh synthetic scratch: %s device=%s inode=%s", scratch.Path, scratch.Identity.Device, scratch.Identity.Inode)
	selected := workspace.Root{
		Path:   scratch.Path,
		Device: scratch.Identity.Device,
		Inode:  scratch.Identity.Inode,
	}
	t.Cleanup(func() {
		if current, err := filesystemclient.ObserveRoot(context.Background(), selected); err != nil || current != selected {
			t.Error("test scratch identity changed")
			return
		}
		if err := os.Remove(scratch.Path); err != nil {
			t.Error("could not remove original empty test directory", err)
		}
	})
	if filepath.Dir(scratch.Path) != "/private/tmp" || !strings.HasPrefix(filepath.Base(scratch.Path), "farol-shell-") {
		t.Fatal("scratch outside the compiler's fixed class")
	}
	observed, err := filesystemclient.ObserveRoot(context.Background(), selected)
	if err != nil || observed != selected {
		t.Fatal("original physical root not retained", err)
	}
	info, err := os.Lstat(scratch.Path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("scratch mode not private", err)
	}
}

// Exercise the real login discovery with a disposable layout. This checks
// name lookup only. The process fixtures separately run under Seatbelt.
func TestNativeWorkspaceFinderLogin(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := account{"fixture", root + "/home", "/bin/bash"}
	node := a.home + "/.nvm/versions/node/v24.10.0/bin"
	goBin := root + "/usr/local/go/bin"
	for _, dir := range []string{node, goBin} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(runtime.GOROOT(), "bin/go"), goBin+"/go"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(node+"/node", []byte("#!/bin/sh\necho fixture\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	plan, err := processclient.DiscoverInstalledHostRuntime(t.Context())
	if err != nil || plan.GitBin() == "" {
		t.Fatal("measured Git required", err)
	}
	login := a.workspaceLogin(root, plan.GitBin())
	cmd := exec.Command(a.shell, "--noprofile", "--norc", "-ec", `
test "$(command -v go)" = "$1/go"
go version
test "$(command -v node)" = "$2/node"
test "$(node)" = fixture
test "$(command -v git)" = "$3/git"
git --version
`, "fixture", goBin, node, plan.GitBin())
	cmd.Dir, cmd.Env = a.home, []string{"HOME=" + a.home, "PATH=" + login.Path, "GOTOOLCHAIN=local"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestNativeWorkspaceBuildCaches(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(project+"/main.go", []byte("package fixture\nconst Value = 42\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err := newScratch(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(s.Path); err != nil {
				t.Error(err)
			}
		})
		env := []string{"HOME=" + project, "GOTOOLCHAIN=local", "GOPROXY=off", "GOCACHE=" + s.Path + "/go-build", "GOMODCACHE=" + s.Path + "/go-mod", "npm_config_cache=" + s.Path + "/npm"}
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin/go"), "build", "-p=2", "-o", "fixture.a", "main.go")
		cmd.Dir, cmd.Env = project, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build: %v: %s", err, out)
		}
		if entries, err := os.ReadDir(s.Path + "/go-build"); err != nil || len(entries) == 0 {
			t.Fatal("missing build cache", err)
		}
		module := s.Path + "/go-mod/dep@v1.0.0"
		if err := os.MkdirAll(module, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(module+"/dep.go", []byte("package dep"), 0444); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(module, 0555); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(s.Path+"/npm", 0700); err != nil {
			t.Fatal(err)
		}
		s.releaseCaches(env)
		if entries, err := os.ReadDir(s.Path); err != nil || len(entries) != 0 {
			t.Fatalf("retained cache: %v %v", entries, err)
		}
	}
}
