//go:build darwin || linux

package verification

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// This fixed vector was generated with Node 24 by createBuildIdentity and
// treeDigest. It uses synthetic, never-executed files; it is not release evidence.
const targetIdentity = `{"schema":1,"product":"Farol","version":"0.1.1-owner.beta.1","bundleId":"io.github.legrch.farol","updateChannel":"github-owner-beta","buildVersion":"2","builtAt":"2026-01-01T00:00:00.000Z","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","sourceDirty":false,"buildId":"46e9de5303a0a5121f6c69a335f48a6c61d638595ed95ac585066eea29f67393"}`
const targetCore = `{"schema":"farol-core-artifact/1","build":{"buildId":"46e9de5303a0a5121f6c69a335f48a6c61d638595ed95ac585066eea29f67393","sourceSHA":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","platform":{"goos":"darwin","goarch":"arm64"}},"binary":{"path":"farol-backend","size":64,"sha256":"7ce100971f64e7001e8fe5a51973ecdfe1ced42befe7ee8d5fd6219506b5393c"}}`
const targetBuild = `{"schema":4,"sourceMode":"head-exact","inputExact":true,"dirty":false,"inputLedgerSha256":"2222222222222222222222222222222222222222222222222222222222222222","product":"Farol","bundleId":"io.github.legrch.farol","version":"0.1.1-owner.beta.1","buildId":"46e9de5303a0a5121f6c69a335f48a6c61d638595ed95ac585066eea29f67393","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","entries":["core-artifact.json","farol-backend","update-archive.py","update-package.mjs"],"entrySha256":{"core-artifact.json":"4664f3445226c3ffe17afd407279b4bb724d36b2cbd6fadd878741b2b39b6c08","farol-backend":"7ce100971f64e7001e8fe5a51973ecdfe1ced42befe7ee8d5fd6219506b5393c","update-archive.py":"ee2b0ee23edb92ddd8fecbf29cd8905b1e201e0e7644e60447d9c3ef718a3951","update-package.mjs":"d9e4beaa8278a153914e021b4753b2148a2dee29c51a8acf30cb8a8809f4d3c9"},"core":{"schema":"farol-core-artifact/1","build":{"buildId":"46e9de5303a0a5121f6c69a335f48a6c61d638595ed95ac585066eea29f67393","sourceSHA":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","platform":{"goos":"darwin","goarch":"arm64"}},"binary":{"path":"farol-backend","size":64,"sha256":"7ce100971f64e7001e8fe5a51973ecdfe1ced42befe7ee8d5fd6219506b5393c"}}}`
const targetPlist = `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>io.github.legrch.farol</string><key>CFBundleShortVersionString</key><string>0.1.1</string><key>CFBundleVersion</key><string>2</string></dict></plist>`
const targetDigest = "0e0ac3a9f2dd3c660493ff5941869a9fdb05721d213d33693a57ac19f96ae8b0"
const targetExtractorDigest = "ee2b0ee23edb92ddd8fecbf29cd8905b1e201e0e7644e60447d9c3ef718a3951"

func targetFixture(t *testing.T) (string, selection.Running, []byte) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "candidate", "private")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "Farol.app")
	files := []struct {
		path, data string
		mode       os.FileMode
	}{
		{"Contents/Info.plist", targetPlist, 0644},
		{"Contents/Resources/app/build-identity.json", targetIdentity, 0644},
		{"Contents/Resources/app/core-artifact.json", targetCore, 0644},
		{"Contents/Resources/app/build-manifest.json", targetBuild, 0644},
		{"Contents/Resources/app/farol-backend", strings.Repeat("x", 64), 0755},
		{"Contents/Resources/app/update-archive.py", "fixture extractor\n", 0755},
		{"Contents/Resources/app/update-package.mjs", "fixture verifier\n", 0644},
		{"Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron", "fixture runtime\n", 0755},
	}
	for _, f := range files {
		name := filepath.Join(app, f.path)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(f.data), f.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(name, f.mode); err != nil {
			t.Fatal(err)
		}
	}
	// Make the modes explicit so the vector is independent of the test umask.
	for _, name := range []string{"", "Contents", "Contents/Resources", "Contents/Resources/app", "Contents/Frameworks", "Contents/Frameworks/Electron Runtime.app", "Contents/Frameworks/Electron Runtime.app/Contents", "Contents/Frameworks/Electron Runtime.app/Contents/MacOS"} {
		if err := os.Chmod(filepath.Join(app, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	m := selection.Manifest{Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta, Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.1.1-owner.beta.1", BuildVersion: "2", SourceCommit: strings.Repeat("a", 40), SourceTreeDigest: strings.Repeat("b", 64), BuildID: "46e9de5303a0a5121f6c69a335f48a6c61d638595ed95ac585066eea29f67393", ArtifactSha256: targetDigest, ArchiveSha256: strings.Repeat("c", 64), ArchiveName: "Farol-0.1.1-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123, Platform: "darwin", Arch: "arm64", Signing: "unsigned"}
	raw := encode(t, m)
	if _, ok := selection.ReadPublished(raw, signature.Pinned()); !ok {
		t.Fatal("fixture manifest is not published")
	}
	approved := selection.Running{Installed: selection.Installed{Version: m.Version, BuildVersion: m.BuildVersion}, Channel: m.Channel, BuildID: m.BuildID, SourceCommit: m.SourceCommit, SourceTreeDigest: m.SourceTreeDigest, Artifact: m.ArtifactSha256}
	return app, approved, raw
}

func TestTargetFixedVector(t *testing.T) {
	for _, scenario := range []string{"valid", "changed image", "different approval", "different selector", "different build", "closed"} {
		t.Run(scenario, func(t *testing.T) {
			app, approved, raw := targetFixture(t)
			if scenario == "different approval" {
				approved.Artifact = strings.Repeat("d", 64)
				if target, err := captureTarget(t.Context(), app, "/Applications/Farol.app", approved, raw, targetExtractorDigest); err == nil {
					target.Close()
					t.Fatal("accepted different independent approval")
				}
				return
			}
			target, err := captureTarget(t.Context(), app, "/Applications/Farol.app", approved, raw, targetExtractorDigest)
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			img := target.Image()
			if _, err := target.Tools(t.Context()); err == nil {
				t.Fatal("tools before selection")
			}
			if scenario == "different selector" {
				img.Digest = strings.Repeat("d", 64)
			}
			target.Select(img)
			if scenario == "different selector" {
				if _, err := target.Tools(t.Context()); err == nil {
					t.Fatal("accepted mismatched selector")
				}
				return
			}
			tools, err := target.Tools(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if tools.Extractor != filepath.Join(app, "Contents/Resources/app/update-archive.py") || tools.Verifier != filepath.Join(app, "Contents/Resources/app/update-package.mjs") || tools.Node != filepath.Join(app, "Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron") {
				t.Fatal("unexpected tool paths", tools)
			}
			if err := tools.Recheck(t.Context()); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "changed image":
				if err := os.WriteFile(tools.Verifier, []byte("changed"), 0644); err != nil {
					t.Fatal(err)
				}
			case "closed":
				if err := target.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "changed image" {
				if err := tools.Recheck(t.Context()); err == nil {
					t.Fatal("recheck accepted changed image")
				}
			}
			build := release.Build{Version: approved.Version, BuildID: approved.BuildID, Digest: approved.Artifact}
			if scenario == "different build" {
				build.BuildID = strings.Repeat("d", 64)
			}
			calls := 0
			err = target.WithExecutable(t.Context(), build, func(path string) error {
				calls++
				if path != filepath.Join(app, "Contents/Resources/app/farol-backend") {
					t.Fatalf("unexpected helper: %s", path)
				}
				return nil
			})
			if scenario == "valid" {
				if err != nil || calls != 1 {
					t.Fatal(calls, err)
				}
				return
			}
			if err == nil || calls != 0 {
				t.Fatal("used changed or closed target", calls, err)
			}
			if err := tools.Recheck(t.Context()); err == nil {
				t.Fatal("recheck accepted revoked target")
			}
		})
	}
}

func TestTargetToolsKeepTheirOriginalIdentity(t *testing.T) {
	for _, change := range []string{"before", "inside", "parent", "sibling", "copied selector"} {
		t.Run(change, func(t *testing.T) {
			app, approved, raw := targetFixture(t)
			target, err := captureTarget(t.Context(), app, "/Applications/Farol.app", approved, raw, targetExtractorDigest)
			if err != nil {
				t.Fatal(err)
			}
			original := *target
			defer original.Close()
			target.Select(target.Image())
			tools, err := target.Tools(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			replace := func() {
				data, err := os.ReadFile(tools.Verifier)
				if err != nil {
					t.Fatal(err)
				}
				name := filepath.Join(filepath.Dir(app), "replacement")
				if err := os.WriteFile(name, data, 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(name, 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(name, tools.Verifier); err != nil {
					t.Fatal(err)
				}
			}
			switch change {
			case "before":
				replace()
			case "parent":
				// Replace an ancestor but retain the original app parent and all tools.
				parent := filepath.Dir(app)
				ancestor := filepath.Dir(parent)
				moved := ancestor + ".held"
				if err := os.Rename(ancestor, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(ancestor, 0700); err != nil {
					t.Fatal(err)
				}
				from := filepath.Join(moved, filepath.Base(parent))
				if err := os.Rename(from, parent); err != nil {
					t.Fatal(err)
				}
			case "sibling":
				if err := os.WriteFile(filepath.Join(filepath.Dir(app), "other"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "copied selector":
				*target = Target{}
				if err := tools.Recheck(t.Context()); err != nil {
					t.Fatal(err)
				}
				return
			}
			calls := 0
			build := release.Build{Version: approved.Version, BuildID: approved.BuildID, Digest: approved.Artifact}
			err = target.WithExecutable(t.Context(), build, func(string) error {
				calls++
				if change == "inside" {
					replace()
				}
				return nil
			})
			if change == "sibling" {
				if err != nil || calls != 1 {
					t.Fatal(calls, err)
				}
				return
			}
			if err == nil || (calls == 1) != (change == "inside") || tools.Recheck(t.Context()) == nil {
				t.Fatalf("changed image accepted: calls=%d err=%v", calls, err)
			}
		})
	}
}

// Ordinary build output may be world-readable. It must not be used as
// the execution directory. Only a separate, privately held image qualifies.
func TestTargetRequiresAPrivateExecutionImage(t *testing.T) {
	app, approved, raw := targetFixture(t)
	if err := os.Chmod(filepath.Dir(app), 0755); err != nil {
		t.Fatal(err)
	}
	if got, err := captureTarget(t.Context(), app, "/Applications/Farol.app", approved, raw, targetExtractorDigest); err == nil {
		got.Close()
		t.Fatal("admitted public-readable build output for execution")
	}
	private, _, _ := targetFixture(t)
	held, err := captureTarget(t.Context(), private, "/Applications/Farol.app", approved, raw, targetExtractorDigest)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := held.Recheck(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureSupervisedUsesPrivateCopyAndOriginalArtifact(t *testing.T) {
	for _, change := range []string{"none", "private root", "artifact", "artifact content", "during", "approval", "installed", "inside slot", "shared", "malformed", "writable root"} {
		t.Run(change, func(t *testing.T) {
			app, approved, raw := targetFixture(t)
			packageDir := filepath.Dir(app)
			if err := os.Chmod(packageDir, 0755); err != nil {
				t.Fatal(err)
			}
			top := filepath.Dir(packageDir)
			private := filepath.Join(top, "private-copy")
			installed := filepath.Join(top, "Applications", "Farol.app")
			if err := os.MkdirAll(installed, 0755); err != nil {
				t.Fatal(err)
			}
			if change == "installed" {
				installed = app
			}
			if change == "inside slot" {
				private = filepath.Join(installed, "private-copy")
			}
			if err := os.Mkdir(private, 0700); err != nil {
				t.Fatal(err)
			}
			if change == "shared" {
				if err := os.Chmod(private, 0755); err != nil {
					t.Fatal(err)
				}
			}
			open := func(path string) *os.File {
				f, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = f.Close() })
				return f
			}
			metadata := filepath.Join(packageDir, "artifact.json")
			document := encode(t, map[string]any{
				"schema": 7, "product": "Farol", "bundleId": "io.github.legrch.farol", "version": approved.Version,
				"buildVersion": approved.BuildVersion, "buildId": approved.BuildID, "sourceCommit": approved.SourceCommit,
				"sourceTreeDigest": approved.SourceTreeDigest, "artifactSha256": approved.Artifact, "sourceDirty": false,
				"notarized": false, "updateChannel": "github-owner-beta", "signing": map[string]string{"kind": "unsigned"},
			})
			if change == "private root" || change == "writable root" {
				mode := os.FileMode(0700)
				if change == "writable root" {
					mode = 0775
				}
				if err := os.Chmod(app, mode); err != nil {
					t.Fatal(err)
				}
			}
			if change == "approval" {
				approved.BuildID = strings.Repeat("3", 64)
			}
			if change == "malformed" {
				document = []byte("{}")
			}
			if err := os.WriteFile(metadata, document, 0644); err != nil {
				t.Fatal(err)
			}
			input := TargetInput{Application: open(app), Private: open(private), Installed: installed, Approved: approved, Artifact: metadata, Manifest: raw}
			target, err := captureSupervised(t.Context(), input, targetExtractorDigest)
			if change != "none" && change != "private root" && change != "artifact" && change != "artifact content" && change != "during" {
				if target != nil || err == nil {
					t.Fatal("accepted invalid provenance")
				}
				if names, e := os.ReadDir(private); e != nil || len(names) != 0 {
					t.Fatal("wrote before admission", names, e)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			alias := *target
			defer target.Close()
			if target.Image().App != filepath.Join(private, "Farol.app") || target.Image().Slot != installed {
				t.Fatal(target.Image())
			}
			expected, ok := selection.ReadSupervised(raw, approved, signature.Pinned())
			other := expected
			other.ArchiveSize++
			if !ok || !target.Approves(t.Context(), target.Image(), expected) || target.Approves(t.Context(), target.Image(), other) {
				t.Fatal("unbound selection")
			}
			target.Select(target.Image())
			tools, err := target.Tools(t.Context())
			if err != nil || tools.Recheck(t.Context()) != nil {
				t.Fatal("tools refused", err)
			}
			replace := func() {
				if err := os.Rename(metadata, metadata+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(metadata, document, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if !target.Retains(t.Context()) {
				t.Fatal("metadata lost before use")
			}
			if change == "artifact content" {
				// The same file and size: only what it says is another build.
				other := bytes.Replace(document, []byte(approved.BuildID), []byte(strings.Repeat("3", 64)), 1)
				if len(other) != len(document) || bytes.Equal(other, document) {
					t.Fatal("the content did not change")
				}
				if err := os.WriteFile(metadata, other, 0644); err != nil {
					t.Fatal(err)
				}
				if target.Retains(t.Context()) {
					t.Fatal("accepted other metadata")
				}
			}
			if change == "artifact" {
				replace()
				if target.Retains(t.Context()) {
					t.Fatal("accepted metadata replacement")
				}
			}
			calls := 0
			err = alias.WithExecutable(t.Context(), release.Build{Version: approved.Version, BuildID: approved.BuildID, Digest: approved.Artifact}, func(name string) error {
				calls++
				if name != filepath.Join(private, helperEntry) {
					t.Fatal("wrong execution path", name)
				}
				if change == "during" {
					replace()
				}
				return nil
			})
			if (err == nil) != (change == "none" || change == "private root") || (calls == 0) != (change == "artifact" || change == "artifact content") {
				t.Fatal(calls, err)
			}
			if change != "none" && change != "private root" && tools.Recheck(t.Context()) == nil {
				t.Fatal("accepted different artifact")
			}
			if alias.Close() != nil || target.Close() != nil || tools.Recheck(t.Context()) == nil {
				t.Fatal("unexpected close result")
			}
		})
	}
}
