package input_test

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
)

func TestClosedPackageSelection(t *testing.T) {
	m := selection.Manifest{Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta, Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.2.0-owner.beta.1", BuildVersion: "15", SourceCommit: strings.Repeat("c", 40), SourceTreeDigest: strings.Repeat("d", 64), BuildID: strings.Repeat("b", 64), ArtifactSha256: strings.Repeat("e", 64), ArchiveSha256: strings.Repeat("f", 64), ArchiveName: "Farol-0.2.0-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123, Platform: "darwin", Arch: "arm64", Signing: "unsigned"}
	manifest := string(marshal(t, m))
	record := string(marshal(t, map[string]any{
		"schema": "farol.closed-package/1", "appPath": "/selection/Farol.app", "artifactFile": "/selection/artifact.json",
		"appIdentity": map[string]string{"device": "1", "inode": "22"}, "artifactIdentity": map[string]string{"device": "1", "inode": "33"},
		"metadataSha256": strings.Repeat("a", 64),
		"expected":       map[string]string{"version": m.Version, "buildVersion": m.BuildVersion, "buildId": m.BuildID, "sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "artifactSha256": m.ArtifactSha256},
	}))
	got, err := native.DecodePackageSelection([]byte(record), []byte(manifest), m.BuildID)
	if err != nil || got.Approved.Artifact != m.ArtifactSha256 || got.Approved.BuildID != m.BuildID || got.Approved.Channel != selection.OwnerBeta || got.AppIdentity.Inode != "22" || got.ArtifactIdentity.Inode != "33" || got.MetadataSHA256 != strings.Repeat("a", 64) {
		t.Fatal(err, got)
	}
	refused := func(t *testing.T, frame, feed, id string) {
		t.Helper()
		if got, err := native.DecodePackageSelection([]byte(frame), []byte(feed), id); err == nil || got != (native.PackageSelection{}) {
			t.Fatal("unexpected admission", got)
		}
	}
	for name, pair := range map[string][2]string{
		"profile":            {"{", "{\"home\":\"/other\","},
		"admission":          {"{", "{\"approved\":true,"},
		"duplicate":          {"{", "{\"sch\\u0065ma\":\"ignored\","},
		"nested duplicate":   {"\"buildId\":", "\"build\\u0049d\":\"extra\",\"buildId\":"},
		"directory":          {"Farol.app", "../Farol.app"},
		"encoding":           {"Farol.app", "\\ud800/Farol.app"},
		"file":               {"artifact.json", "other.json"},
		"alias":              {"\"33\"", "\"22\""},
		"noncanonical":       {"\"22\"", "\"022\""},
		"overflow":           {"\"22\"", "\"18446744073709551616\""},
		"unknown descriptor": {"\"22\"", "\"0\""},
		"metadata":           {strings.Repeat("a", 64), strings.Repeat("F", 64)},
		"build":              {m.BuildID, strings.Repeat("c", 64)},
		"commit":             {m.SourceCommit, strings.Repeat("f", 40)},
		"tree":               {m.SourceTreeDigest, strings.Repeat("f", 64)},
		"artifact":           {m.ArtifactSha256, strings.Repeat("0", 64)},
		"version":            {m.Version, "0.2.1-owner.beta.2"},
		"revision":           {"\"15\"", "\"16\""},
	} {
		t.Run(name, func(t *testing.T) {
			changed := strings.Replace(record, pair[0], pair[1], 1)
			if changed == record {
				t.Fatal("missing mutation")
			}
			refused(t, changed, manifest, m.BuildID)
		})
	}
	refused(t, record, manifest, strings.Repeat("f", 64))
	refused(t, record, strings.Replace(manifest, "{", "{\"schema\":\"other\",", 1), m.BuildID)
	refused(t, record+"\\n{}", manifest, m.BuildID)
	refused(t, record+strings.Repeat(" ", native.MaxPackageSelection), manifest, m.BuildID)
	refused(t, record, manifest+strings.Repeat(" ", 16384), m.BuildID)
}
