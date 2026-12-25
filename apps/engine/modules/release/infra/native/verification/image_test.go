//go:build unix

package verification

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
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
	image := NewImage(trees)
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
	image := NewImage(&measured{})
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
