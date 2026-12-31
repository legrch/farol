//go:build darwin || linux

package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func imageFixtureRoot(t *testing.T, path string) workspace.Root {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	v := info.Sys().(*syscall.Stat_t)
	return workspace.Root{Path: path, Device: strconv.FormatUint(uint64(v.Dev), 10), Inode: strconv.FormatUint(uint64(v.Ino), 10)}
}

// Native disposable filesystem and actual shared File producers. Publication
// callbacks are lease doubles; no Shell capability or Commands grant exists.
func TestNativeComputerFileImageProtectionIndependentOfCommands(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(base, "dev-core")
	for _, dir := range []string{image, filepath.Join(base, "home")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	payload := []byte("original image\n")
	target := filepath.Join(image, "preload.cjs")
	if err := os.WriteFile(target, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(image, filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(base, "hardlink.cjs")); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(payload)
	hash := hex.EncodeToString(digest[:])
	owners, err := NewPoliciesWithImage(filepath.Join(base, "home"), imageFixtureRoot(t, image))
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		t.Run(string(policy), func(t *testing.T) {
			for _, selected := range []struct{ root, path string }{
				{base, "dev-core/preload.cjs"}, {image, "preload.cjs"},
				{base, "alias/preload.cjs"}, {base, "hardlink.cjs"},
				{base, "dev-core/new/created.txt"},
			} {
				for _, op := range []mutation.Operation{
					mutation.Write{RelativePath: selected.path, Content: "replacement", ExpectedSHA256: &hash},
					mutation.Edit{RelativePath: selected.path, ExpectedSHA256: hash, Edits: []mutation.TextEdit{{OldText: "original", NewText: "changed"}}},
				} {
					publications := 0
					request := client.MutationRequest{Workspace: client.MutationDescriptor{FilePolicy: policy, WorkspaceID: "fixture", Root: selected.root, ApprovedRoot: imageFixtureRoot(t, selected.root)}, Operation: op,
						BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { publications++; return publish() }}
					receipt, err := owners.Mutate(context.Background(), request)
					if receipt != nil || err == nil || !strings.Contains(err.Error(), "WORKSPACE_PATH_REFUSED") || publications != 0 {
						t.Fatalf("protected route %s/%s: receipt=%v error=%v publications=%d", selected.root, selected.path, receipt, err, publications)
					}
				}
			}
			if actual, err := os.ReadFile(target); err != nil || string(actual) != string(payload) {
				t.Fatal("protected image changed", err)
			}
			request := client.MutationRequest{Workspace: client.MutationDescriptor{FilePolicy: policy, WorkspaceID: "fixture", Root: base, ApprovedRoot: imageFixtureRoot(t, base)}, Operation: mutation.Write{RelativePath: "ordinary-" + string(policy) + ".txt", Content: "allowed"}, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { return publish() }}
			receipt, err := owners.Mutate(context.Background(), request)
			if err != nil || receipt == nil {
				t.Fatal("ordinary sibling refused", err)
			}
		})
	}
	// A moved protected object remains protected by identity at its new path.
	moved := filepath.Join(base, "moved-image")
	if err := os.Rename(image, moved); err != nil {
		t.Fatal(err)
	}
	request := client.MutationRequest{Workspace: client.MutationDescriptor{FilePolicy: authority.RootScopedFiles, WorkspaceID: "fixture", Root: base, ApprovedRoot: imageFixtureRoot(t, base)}, Operation: mutation.Write{RelativePath: "moved-image/preload.cjs", Content: "replacement", ExpectedSHA256: &hash}, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { return publish() }}
	if _, err := owners.Mutate(context.Background(), request); err == nil || !strings.Contains(err.Error(), "WORKSPACE_PATH_REFUSED") {
		t.Fatal("moved image lost protection", err)
	}
}

func TestComputerImageRootBindsKernelExecutable(t *testing.T) {
	root, err := ImageRoot()
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	expected := imageFixtureRoot(t, filepath.Dir(executable))
	if root != expected {
		t.Fatalf("image root not bound to actual executable: %+v", root)
	}
}

// This verifies the actual file producers on a disposable filesystem. Shell
// confinement and profile-descriptor lifetime are separate requirements.
func TestNativeComputerStateMutationProtection(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	image, state := filepath.Join(base, "image"), filepath.Join(base, "computer")
	for _, dir := range []string{image, state, filepath.Join(base, "home")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	payload := []byte("original")
	for _, dir := range []string{image, state} {
		if err := os.WriteFile(filepath.Join(dir, "sentinel.txt"), payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	digest := sha256.Sum256(payload)
	hash := hex.EncodeToString(digest[:])
	owners, err := NewPoliciesWithImage(filepath.Join(base, "home"), imageFixtureRoot(t, image), imageFixtureRoot(t, state))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(state, filepath.Join(base, "moved-state")); err != nil {
		t.Fatal(err)
	}
	state = filepath.Join(base, "moved-state")
	if err := os.Symlink(state, filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		for _, path := range []string{"moved-state/new.txt", "moved-state/sub/new.txt", "alias/new.txt"} {
			calls := 0
			r := client.MutationRequest{Workspace: client.MutationDescriptor{FilePolicy: policy, WorkspaceID: "fixture", Root: base, ApprovedRoot: imageFixtureRoot(t, base)}, Operation: mutation.Write{RelativePath: path, Content: "fixture"}, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { calls++; return publish() }}
			if receipt, err := owners.Mutate(context.Background(), r); receipt != nil || err == nil || !strings.Contains(err.Error(), "WORKSPACE_PATH_REFUSED") || calls != 0 {
				t.Fatalf("state mutation admitted: %s %s", policy, path)
			}
		}
		for _, selected := range []struct{ root, path string }{
			{base, "moved-state/sentinel.txt"}, {state, "sentinel.txt"}, {base, "image/sentinel.txt"},
		} {
			for _, op := range []mutation.Operation{
				mutation.Write{RelativePath: selected.path, Content: "replacement", ExpectedSHA256: &hash},
				mutation.Edit{RelativePath: selected.path, ExpectedSHA256: hash, Edits: []mutation.TextEdit{{OldText: "original", NewText: "changed"}}},
			} {
				calls := 0
				r := client.MutationRequest{Workspace: client.MutationDescriptor{FilePolicy: policy, WorkspaceID: "fixture", Root: selected.root, ApprovedRoot: imageFixtureRoot(t, selected.root)}, Operation: op, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { calls++; return publish() }}
				receipt, err := owners.Mutate(context.Background(), r)
				if receipt != nil || err == nil || !strings.Contains(err.Error(), "WORKSPACE_PATH_REFUSED") || calls != 0 {
					t.Fatalf("protected overwrite %s/%s: receipt=%v error=%v publications=%d", selected.root, selected.path, receipt, err, calls)
				}
			}
		}
		for _, dir := range []string{state, image} {
			if got, err := os.ReadFile(filepath.Join(dir, "sentinel.txt")); err != nil || string(got) != string(payload) {
				t.Fatalf("protected bytes changed: %s: %v", dir, err)
			}
		}
		r := client.MutationRequest{Workspace: client.MutationDescriptor{FilePolicy: policy, WorkspaceID: "fixture", Root: base, ApprovedRoot: imageFixtureRoot(t, base)}, Operation: mutation.Write{RelativePath: "ordinary-" + string(policy) + ".txt", Content: "fixture"}, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { return publish() }}
		if receipt, err := owners.Mutate(context.Background(), r); err != nil || receipt == nil {
			t.Fatalf("sibling refused: %v", err)
		}
	}
}

func TestImageDirectoryCoversTheWholeBundleOfAPackagedBackend(t *testing.T) {
	for executable, want := range map[string]string{
		"/Applications/Farol.app/Contents/Resources/app/farol-backend": "/Applications/Farol.app",
		"/Applications/Farol.app/Contents/Resources/app/other":         "/Applications/Farol.app/Contents/Resources/app",
		"/Applications/Farol.app/Contents/Resources/bin/farol-backend": "/Applications/Farol.app/Contents/Resources/bin",
		"/Applications/Farol.app/Contents/Other/app/farol-backend":     "/Applications/Farol.app/Contents/Other/app",
		"/Applications/Farol.app/Other/Resources/app/farol-backend":    "/Applications/Farol.app/Other/Resources/app",
		"/work/dev-core/farol-backend":                                 "/work/dev-core",
	} {
		if got := imageDirectory(executable); got != want {
			t.Fatal(executable, got)
		}
	}
}

func TestProtectedRootCarriesDecimalIdentity(t *testing.T) {
	want := workspace.Root{Path: "/state", Device: "18446744073709551615", Inode: "9007199254740993"}
	if got := ProtectedRoot("/state", 18446744073709551615, 9007199254740993); got != want {
		t.Fatal(got)
	}
}
