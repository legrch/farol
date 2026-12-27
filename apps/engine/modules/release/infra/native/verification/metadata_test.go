//go:build darwin || linux

package verification

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestHeldArtifact(t *testing.T) {
	m := selection.Manifest{Channel: selection.OwnerBeta, Product: "Farol", BundleID: "example", Version: "1", BuildVersion: "2", SourceCommit: "commit", SourceTreeDigest: "tree", BuildID: "build", ArtifactSha256: "digest", Signing: "unsigned"}
	artifact := map[string]any{"schema": 7, "product": m.Product, "bundleId": m.BundleID, "version": m.Version, "buildVersion": m.BuildVersion, "sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "buildId": m.BuildID, "artifactSha256": m.ArtifactSha256, "sourceDirty": false, "notarized": false, "updateChannel": "github-owner-beta", "signing": map[string]any{"kind": "unsigned"}}
	raw, err := json.Marshal(artifact)
	if err != nil {
		t.Fatal(err)
	}
	fixture := func(t *testing.T, data []byte) string {
		t.Helper()
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "artifact.json")
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	t.Run("valid and closed", func(t *testing.T) {
		p := fixture(t, raw)
		h, err := holdArtifact(t.Context(), p, m, sum(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err = h.check(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err = h.close(); err != nil {
			t.Fatal(err)
		}
		if h.check(t.Context()) == nil {
			t.Fatal("accepted closed handle")
		}
	})
	for name, data := range map[string][]byte{
		"missing sourceDirty": []byte(strings.Replace(string(raw), `"sourceDirty":false,`, "", 1)),
		"dirty":               []byte(strings.Replace(string(raw), `"sourceDirty":false`, `"sourceDirty":true`, 1)),
		"malformed":           []byte("{"),
		"legacy":              []byte(strings.Replace(string(raw), `"schema":7`, `"schema":6`, 1)),
		"wrong claims":        []byte(strings.Replace(string(raw), `"buildId":"build"`, `"buildId":"other"`, 1)),
		"oversize":            []byte(strings.Repeat("x", 65537)),
	} {
		t.Run(name, func(t *testing.T) {
			if h, err := holdArtifact(t.Context(), fixture(t, data), m, sum(data)); err == nil {
				h.close()
				t.Fatal("accepted invalid metadata")
			}
		})
	}
	t.Run("replacement and sticky failure", func(t *testing.T) {
		p := fixture(t, raw)
		h, err := holdArtifact(t.Context(), p, m, sum(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer h.close()
		old := p + ".old"
		if err = os.Rename(p, old); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(p, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if h.check(t.Context()) == nil {
			t.Fatal("accepted replacement")
		}
		os.Remove(p)
		os.Rename(old, p)
		if h.check(t.Context()) == nil {
			t.Fatal("recovered after refusal")
		}
	})
	t.Run("changed contents", func(t *testing.T) {
		p := fixture(t, raw)
		h, err := holdArtifact(t.Context(), p, m, sum(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer h.close()
		if err = os.WriteFile(p, append(raw, ' '), 0600); err != nil {
			t.Fatal(err)
		}
		if h.check(t.Context()) == nil {
			t.Fatal("accepted changed bytes")
		}
	})
	t.Run("unsafe file and ancestor", func(t *testing.T) {
		p := fixture(t, raw)
		if err := os.Chmod(p, 0666); err != nil {
			t.Fatal(err)
		}
		if h, err := holdArtifact(t.Context(), p, m, sum(raw)); err == nil {
			h.close()
			t.Fatal("accepted writable file")
		}
		os.Chmod(p, 0600)
		os.Chmod(filepath.Dir(p), 0777)
		if h, err := holdArtifact(t.Context(), p, m, sum(raw)); err == nil {
			h.close()
			t.Fatal("accepted writable parent")
		}
	})
	t.Run("link", func(t *testing.T) {
		p := fixture(t, raw)
		original := p + ".original"
		if err := os.Rename(p, original); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(original, p); err != nil {
			t.Fatal(err)
		}
		if h, err := holdArtifact(t.Context(), p, m, sum(raw)); err == nil {
			h.close()
			t.Fatal("accepted symlink")
		}
	})
}
