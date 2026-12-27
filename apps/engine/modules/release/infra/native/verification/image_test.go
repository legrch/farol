//go:build unix

package verification

import (
	"context"
	"encoding/json"
	"errors"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

type measured struct {
	app, digest string
	err         error
}

func (m *measured) Measure(_ context.Context, app, digest string) error {
	m.app, m.digest = app, digest
	return m.err
}

func TestToolsBelongToTheImageThatWasCaptured(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(home, "Farol.app")
	captured := delivery.Image{Extractor: app + "/x", Verifier: app + "/v", Node: app + "/n", App: app, Digest: "digest"}
	trees := &measured{}
	image := NewImage(trees, signature.Pin{})
	image.Select(captured)
	tools, err := image.Tools(t.Context())
	if err != nil || tools.Extractor != app+"/x" || tools.Verifier != app+"/v" || tools.Node != app+"/n" {
		t.Fatal(tools, err)
	}
	if err := tools.recheck(t.Context()); err != nil || trees.app != app || trees.digest != "digest" {
		t.Error(trees, err)
	}
	trees.err = errors.New("changed")
	if tools.recheck(t.Context()) == nil {
		t.Error("a changed image still judges")
	}
	trees.err = nil
	if err := os.Chmod(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if tools.recheck(t.Context()) == nil {
		t.Error("an image that others can reach still judges")
	}
}

func TestToolsNeedAnImage(t *testing.T) {
	image := NewImage(&measured{}, signature.Pin{})
	whole := delivery.Image{Extractor: "/a/x", Verifier: "/a/v", Node: "/a/n"}
	for name, change := range map[string]func(*delivery.Image){
		"none was selected": func(i *delivery.Image) { *i = delivery.Image{} },
		"a relative path":   func(i *delivery.Image) { i.Node = "n" },
		"a path with steps": func(i *delivery.Image) { i.Extractor = "/a/../x" },
		"outside the image": func(i *delivery.Image) { i.App = "/b" },
	} {
		selected := whole
		change(&selected)
		image.Select(selected)
		if tools, err := image.Tools(t.Context()); err == nil {
			t.Errorf("%s: %+v", name, tools)
		}
	}
	// An installation without a captured image has nothing to measure.
	image.Select(whole)
	tools, err := image.Tools(t.Context())
	if err != nil || tools.recheck(t.Context()) != nil {
		t.Error(tools, err)
	}
}

// The pin of a signed installation comes from the manifest of the image that was
// measured, and from nothing else.
func TestTheExtractorIsPinnedByTheMeasuredImage(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for name, row := range map[string]struct {
		manifest  string
		extractor string
		want      string
	}{
		"named":       {`{"entrySha256":{"update-archive.py":"` + digest + `"}}`, "", digest},
		"not named":   {`{"entrySha256":{}}`, "", ""},
		"no digest":   {`{"entrySha256":{"update-archive.py":"aa"}}`, "", ""},
		"cut":         {`{"entrySha256":`, "", ""},
		"no manifest": {"", "", ""},
		"an extractor that the manifest does not mean": {`{"entrySha256":{"update-archive.py":"` + digest + `"}}`, "Contents/update-archive.py", ""},
	} {
		t.Run(name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(home, 0o700); err != nil {
				t.Fatal(err)
			}
			app := filepath.Join(home, "Farol.app")
			resources := filepath.Join(app, "Contents/Resources/app")
			if err := os.MkdirAll(resources, 0o755); err != nil {
				t.Fatal(err)
			}
			if row.manifest != "" {
				write(t, filepath.Join(resources, "build-manifest.json"), []byte(row.manifest))
			}
			extractor := filepath.Join(resources, "update-archive.py")
			if row.extractor != "" {
				extractor = filepath.Join(app, row.extractor)
			}
			image := NewImage(&measured{}, signature.Of("TESTTEAM00"))
			image.Select(delivery.Image{Extractor: extractor, Verifier: app + "/v", Node: app + "/n", App: app, Digest: "digest"})
			tools, err := image.Tools(t.Context())
			if err != nil || tools.Pin == nil {
				t.Fatal("no pin", err)
			}
			got, err := tools.Pin()
			if got != row.want || (err == nil) != (row.want != "") {
				t.Errorf("%q, %v", got, err)
			}
		})
	}
	image := NewImage(&measured{}, signature.Of("TESTTEAM00"))
	image.Select(delivery.Image{Extractor: "/a/x", Verifier: "/a/v", Node: "/a/n"})
	if _, err := image.Tools(t.Context()); err == nil {
		t.Error("a signed build works with tools that nothing names")
	}
}

// Synthetic, non-running bytes. The independent measurement is a double;
// this checks the physical pins and declaration, not publisher trust.
type helperTree struct {
	app     string
	build   release.Build
	changed bool
	measure func()
}

func (s *helperTree) observe(ctx context.Context, parent *folder, build release.Build) bool {
	if s.measure != nil {
		s.measure()
	}
	return s.app == filepath.Join(parent.path, verification.App) && s.build == build && !s.changed && ctx.Err() == nil
}

func helperImageFixture(t *testing.T) (*helperTree, selection.Manifest, string, []byte) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil || os.Chmod(root, 0700) != nil {
		t.Fatal("temporary root", err)
	}
	docs := cases(t).Package
	body := []byte(strings.Repeat("x", 64))
	set(docs["core"], []any{"binary", "sha256"}, sum(body))
	decl := encode(t, docs["core"])
	docs["build"]["core"] = docs["core"]
	set(docs["build"], []any{"entrySha256", "core-artifact.json"}, sum(decl))
	set(docs["build"], []any{"entrySha256", "farol-backend"}, sum(body))
	write(t, filepath.Join(root, verification.Manifest), encode(t, docs["build"]))
	write(t, filepath.Join(root, verification.Core), decl)
	binary := filepath.Join(root, helperEntry)
	write(t, binary, body)
	if err := os.Chmod(binary, 0755); err != nil {
		t.Fatal(err)
	}
	var m selection.Manifest
	if err := json.Unmarshal(encode(t, docs["manifest"]), &m); err != nil {
		t.Fatal(err)
	}
	return &helperTree{app: filepath.Join(root, verification.App), build: release.Build{Version: m.Version, BuildID: m.BuildID, Digest: m.ArtifactSha256}}, m, binary, body
}

func TestHelperImageChecksTheSamePrivateTarget(t *testing.T) {
	for _, scenario := range []string{"valid", "replaced", "mode", "digest", "link", "tree", "directory", "core", "other target", "changed on launch", "changed during measurement", "cancelled", "closed"} {
		t.Run(scenario, func(t *testing.T) {
			tree, m, path, body := helperImageFixture(t)
			image, err := captureHelper(t.Context(), tree.app, m, tree.observe)
			if err != nil {
				t.Fatal(err)
			}
			copy := *image
			defer image.Close()
			require := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			replace := func() { require(os.Rename(path, path+".old")); require(os.WriteFile(path, body, 0755)) }
			target := tree.build
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch scenario {
			case "replaced":
				replace()
			case "mode":
				require(os.Chmod(path, 0775))
			case "digest":
				require(os.WriteFile(path, []byte(strings.Repeat("y", len(body))), 0755))
			case "link":
				require(os.Rename(path, path+".old"))
				require(os.Symlink("farol-backend.old", path))
			case "tree":
				tree.changed = true
			case "directory":
				require(os.Chmod(filepath.Dir(tree.app), 0755))
			case "core":
				require(os.WriteFile(filepath.Join(filepath.Dir(path), "core-artifact.json"), []byte("{}"), 0600))
			case "other target":
				target.Digest = strings.Repeat("f", 64)
			case "changed during measurement":
				tree.measure = replace
			case "cancelled":
				cancel()
			case "closed":
				require(copy.Close())
			}
			calls := 0
			err = image.WithExecutable(ctx, target, func(got string) error {
				calls++
				if got != path {
					t.Fatalf("unexpected binary %q", got)
				}
				if scenario == "changed on launch" {
					replace()
				}
				return nil
			})
			if (err == nil) != (scenario == "valid") || (calls != 0) != (scenario == "valid" || scenario == "changed on launch") {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if scenario == "tree" || scenario == "other target" || scenario == "changed on launch" {
				tree.changed = false
				if copy.WithExecutable(t.Context(), tree.build, func(string) error { t.Fatal("used after refusal"); return nil }) == nil {
					t.Fatal("cleared refusal")
				}
			}
		})
	}
}

func TestHelperImageCaptureRejectsUnboundBytes(t *testing.T) {
	for _, scenario := range []string{"app", "core", "wrong build", "missing", "mode", "bytes", "tree", "parent"} {
		t.Run(scenario, func(t *testing.T) {
			tree, m, path, body := helperImageFixture(t)
			app := tree.app
			var err error
			switch scenario {
			case "app":
				app = filepath.Dir(path)
			case "core":
				err = os.WriteFile(filepath.Join(filepath.Dir(path), "core-artifact.json"), []byte("{}"), 0600)
			case "wrong build":
				m.BuildID = strings.Repeat("0", 64)
				tree.build.BuildID = m.BuildID
			case "missing":
				err = os.Remove(path)
			case "mode":
				err = os.Chmod(path, 0644)
			case "bytes":
				err = os.WriteFile(path, []byte(strings.Repeat("z", len(body))), 0755)
			case "tree":
				tree.changed = true
			case "parent":
				err = os.Chmod(filepath.Dir(app), 0755)
			}
			if err != nil {
				t.Fatal(err)
			}
			if h, err := captureHelper(t.Context(), app, m, tree.observe); err == nil || h != nil {
				if h != nil {
					h.Close()
				}
				t.Fatal("accepted changed target")
			}
		})
	}
}

func TestHelperNeedsTheImageOfTheRunningBuild(t *testing.T) {
	for _, scenario := range []string{"valid", "no image", "no digest", "other digest", "other version", "other build", "changed tree"} {
		t.Run(scenario, func(t *testing.T) {
			tree, _, binary, _ := helperImageFixture(t)
			trees := &measured{}
			image := NewImage(trees, signature.Pin{})
			captured, running := delivery.Image{App: tree.app, Digest: tree.build.Digest}, tree.build
			switch scenario {
			case "no image":
				captured.App = ""
			case "no digest":
				captured.Digest, running.Digest = "", ""
			case "other digest":
				running.Digest = strings.Repeat("f", 64)
			case "other version":
				running.Version = "99.0.0"
			case "other build":
				running.BuildID = strings.Repeat("f", 64)
			case "changed tree":
				trees.err = errors.New("changed")
			}
			image.Select(captured)
			helper, err := image.Helper(t.Context(), running)
			if scenario != "valid" {
				if err == nil {
					_ = helper.Close()
					t.Fatal("supplied a helper")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer helper.Close()
			// A later selection does not replace the captured helper.
			image.Select(delivery.Image{App: "/other", Digest: "other"})
			var path string
			use := func(got string) error { path = got; return nil }
			if err := helper.WithExecutable(t.Context(), running, use); err != nil || path != binary || trees.app != tree.app || trees.digest != running.Digest {
				t.Fatal(path, trees, err)
			}
		})
	}
}
