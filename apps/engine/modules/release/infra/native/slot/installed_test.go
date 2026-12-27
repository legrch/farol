//go:build darwin || linux

package slot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
)

func TestTheSlotHoldsABuildByItsWholeContentAndItsIdentity(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(home, "Farol.app")
	for _, folder := range []string{"", "Contents", "Contents/Resources", "Contents/Resources/app"} {
		if err := os.Mkdir(filepath.Join(slot, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for from, to := range map[string]string{"oracle-width3.bplist": "Contents/Info.plist", "oracle.json": "Contents/Resources/app/build-identity.json"} {
		data, err := os.ReadFile(filepath.Join("..", "identity", "testdata", from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(slot, to), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	linked := filepath.Join(home, "Linked.app")
	if err := os.Symlink(slot, linked); err != nil {
		t.Fatal(err)
	}
	// The digest is one of the vectors of the tree package.
	build := release.Build{Digest: "727b301b3e3faa2e90eb6d83a352a723773647490782ba472993bcf30e506178", Version: "1.2.3-preview.4", BuildID: strings.Repeat("a", 64)}
	other, renamed := build, build
	other.Digest, renamed.Version = strings.Repeat("b", 64), "1.2.4"
	for name, row := range map[string]struct {
		slot    string
		build   release.Build
		held    bool
		unknown bool
	}{
		"the build":               {slot, build, true, false},
		"another content":         {slot, other, false, false},
		"another name for it":     {slot, renamed, false, true},
		"nothing":                 {filepath.Join(home, "None.app"), build, false, true},
		"no folder either":        {filepath.Join(home, "none", "Farol.app"), build, false, true},
		"a link to it":            {linked, build, false, true},
		"a path that is relative": {"Farol.app", build, false, true},
	} {
		if held, err := (Installed{}).Holds(t.Context(), row.slot, row.build); held != row.held || (err != nil) != row.unknown {
			t.Errorf("%s: %v, %v", name, held, err)
		}
	}
}

// These fixed documents and whole-tree digests were generated independently with
// createBuildIdentity and treeDigest (Node 24). They describe a disposable tree,
// not a signed package or an installed application.
func TestInstalledSourceMeasuresApprovedOwnerBeta(t *testing.T) {
	const identity = `{"schema":1,"product":"Farol","version":"1.2.3-owner.beta.4","bundleId":"io.github.legrch.farol","updateChannel":"github-owner-beta","buildVersion":"76","builtAt":"2026-12-26T00:00:00.000Z","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","sourceDirty":false,"buildId":"7c0883909e01e4b12ba97946faf02c05df50478d61dff189988992771d39d276"}`
	const plist = `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>io.github.legrch.farol</string><key>CFBundleShortVersionString</key><string>1.2.3</string><key>CFBundleVersion</key><string>76</string></dict></plist>`
	const digest = "bf004085721e5e795ddba9e5599455eff829efd3a1bd66a12e6c624d8986e341"
	const wrongPlistDigest = "f87d72651ae8c7240db7a5bb08c94c3da8e763ba7c018accc484ee1876f7c533"
	const duplicateDigest = "c44b09f7c5d1ac5c64b4156170f8a4a5d3d6129291e01281b92ec10367133be5"
	build := release.Build{Digest: digest, Version: "1.2.3-owner.beta.4", BuildID: "7c0883909e01e4b12ba97946faf02c05df50478d61dff189988992771d39d276"}
	want := selection.Running{Installed: selection.Installed{Version: build.Version, BuildVersion: "76"}, Channel: selection.OwnerBeta, BuildID: build.BuildID, SourceCommit: strings.Repeat("a", 40), SourceTreeDigest: strings.Repeat("b", 64), Artifact: digest}
	for _, row := range []struct {
		name    string
		mutate  func(*testing.T, string, *release.Build)
		refusal tree.Code
	}{
		{"owner beta", nil, ""},
		{"wrong approved digest", func(_ *testing.T, _ string, b *release.Build) { b.Digest = strings.Repeat("c", 64) }, tree.CodeDigest},
		{"wrong approved version", func(_ *testing.T, _ string, b *release.Build) { b.Version = "1.2.3-owner.beta.5" }, tree.CodeIdentity},
		{"wrong approved build id", func(_ *testing.T, _ string, b *release.Build) { b.BuildID = strings.Repeat("c", 64) }, tree.CodeIdentity},
		{"additional file", func(t *testing.T, app string, _ *release.Build) {
			if err := os.WriteFile(filepath.Join(app, "extra"), []byte("extra"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, tree.CodeDigest},
		{"wrong bundle version with matching tree", func(t *testing.T, app string, b *release.Build) {
			if err := os.WriteFile(filepath.Join(app, "Contents/Info.plist"), []byte(strings.Replace(plist, "<string>76</string>", "<string>77</string>", 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			b.Digest = wrongPlistDigest
		}, tree.CodeIdentity},
		{"duplicate identity key with matching tree", func(t *testing.T, app string, b *release.Build) {
			if err := os.WriteFile(filepath.Join(app, "Contents/Resources/app/build-identity.json"), []byte(strings.Replace(identity, `"buildVersion":"76"`, `"buildVersion":"76","buildVersion":"76"`, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			b.Digest = duplicateDigest
		}, tree.CodeIdentity},
	} {
		t.Run(row.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			app := filepath.Join(home, "Farol.app")
			if err := os.MkdirAll(filepath.Join(app, "Contents/Resources/app"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(app, "Contents/Info.plist"), []byte(plist), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(app, "Contents/Resources/app/build-identity.json"), []byte(identity), 0o600); err != nil {
				t.Fatal(err)
			}
			approved := build
			if row.mutate != nil {
				row.mutate(t, app, &approved)
			}
			parent, err := os.Open(home)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			got, err := (Installed{}).Source(t.Context(), parent, approved)
			if row.refusal == "" {
				if err != nil || got != want {
					t.Fatalf("Source = %+v, %v; want %+v", got, err, want)
				}
				return
			}
			var failure *tree.Error
			if !errors.As(err, &failure) || failure.Code != row.refusal {
				t.Fatalf("Source error = %v, want %s", err, row.refusal)
			}
			if err == nil || got != (selection.Running{}) {
				t.Fatalf("Source = %+v, %v; want empty result and error", got, err)
			}
		})
	}
}
