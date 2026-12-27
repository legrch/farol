package input_test

import (
	"reflect"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
)

// These are wire observations only. Decoding cannot establish physical ownership.
func closedUpdateFrame(t *testing.T) (string, updater.Installation) {
	t.Helper()
	m := selection.Manifest{
		Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta,
		Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.2.0-owner.beta.1", BuildVersion: "15",
		SourceCommit: strings.Repeat("c", 40), SourceTreeDigest: strings.Repeat("d", 64),
		BuildID: strings.Repeat("b", 64), ArtifactSha256: strings.Repeat("e", 64), ArchiveSha256: strings.Repeat("f", 64),
		ArchiveName: "Farol-0.2.0-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123,
		Platform: "darwin", Arch: "arm64", Signing: "unsigned",
	}
	record := marshal(t, map[string]any{
		"schema": "farol.closed-package/1", "appPath": "/selection/Farol.app", "artifactFile": "/selection/artifact.json",
		"appIdentity": map[string]string{"device": "1", "inode": "22"}, "artifactIdentity": map[string]string{"device": "1", "inode": "33"},
		"metadataSha256": strings.Repeat("a", 64),
		"expected": map[string]string{
			"version": m.Version, "buildVersion": m.BuildVersion, "buildId": m.BuildID,
			"sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "artifactSha256": m.ArtifactSha256,
		},
	})
	want := updater.Installation{
		ProfileMarkerSHA256: strings.Repeat("7", 64),
		Source:              release.Build{Version: "0.1.0-owner.beta.9", BuildID: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64)},
		Target:              release.Build{Version: m.Version, BuildID: m.BuildID, Digest: m.ArtifactSha256},
		ArchivePath:         "/archive/" + m.ArchiveName, PrivateDirectory: "/scratch", RecoveryParent: "/recovery", RecoveryID: strings.Repeat("3", 32),
		Selection: strings.Replace(string(record), "{", "{\n  ", 1),
		Manifest:  []byte(strings.Replace(string(marshal(t, m)), "{", "{\n\t", 1)),
	}
	source := marshal(t, map[string]string{"version": want.Source.Version, "buildId": want.Source.BuildID, "digest": want.Source.Digest})
	frame := `{"schema":"farol.closed-update/1","selection":` + want.Selection +
		`,"expectedSource":` + string(source) + `,"archivePath":"` + want.ArchivePath +
		`","manifest":` + string(want.Manifest) + `,"privateDirectory":"/scratch","recoveryParent":"/recovery","recoveryId":"` + want.RecoveryID +
		`","profileMarkerSha256":"` + want.ProfileMarkerSHA256 + `"}`
	return frame, want
}

func TestDecodeClosedUpdate(t *testing.T) {
	frame, want := closedUpdateFrame(t)
	raw := []byte(frame + strings.Repeat(" ", 65536-len(frame)))
	got, err := native.DecodeClosedUpdate(raw, want.Target.BuildID)
	clear(raw)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected installation or changed embedded bytes: %+v / %v", got, err)
	}
}

func TestDecodeClosedUpdateRefusesPartialResults(t *testing.T) {
	frame, want := closedUpdateFrame(t)
	refuse := func(t *testing.T, raw, buildID string) {
		t.Helper()
		if got, err := native.DecodeClosedUpdate([]byte(raw), buildID); err == nil || !reflect.DeepEqual(got, updater.Installation{}) {
			t.Fatalf("expected refusal with zero installation, got %+v / %v", got, err)
		}
	}
	refuse(t, frame, want.Source.BuildID)
	refuse(t, frame+strings.Repeat(" ", 65537-len(frame)), want.Target.BuildID)
	refuse(t, frame+" {}", want.Target.BuildID)
	refuse(t, "", want.Target.BuildID)
	marker := `"profileMarkerSha256":"` + want.ProfileMarkerSHA256 + `"`
	for name, change := range map[string][2]string{
		"schema":                 {"farol.closed-update/1", "farol.closed-update/2"},
		"missing marker":         {"," + marker, ""},
		"marker case alias":      {"profileMarkerSha256", "profileMarkerSHA256"},
		"duplicate marker":       {marker, marker + "," + marker},
		"marker number":          {marker, `"profileMarkerSha256":123`},
		"marker null":            {marker, `"profileMarkerSha256":null`},
		"marker length":          {want.ProfileMarkerSHA256, strings.Repeat("7", 63)},
		"marker case":            {want.ProfileMarkerSHA256, strings.Repeat("A", 64)},
		"marker alphabet":        {want.ProfileMarkerSHA256, strings.Repeat("g", 64)},
		"missing recovery ID":    {"recoveryId", "otherId"},
		"invalid recovery ID":    {want.RecoveryID, strings.Repeat("F", 32)},
		"recovery as path":       {want.RecoveryID, "../saved"},
		"duplicate root":         {`{"schema":`, `{"sch\u0065ma":null,"schema":`},
		"duplicate source":       {`"expectedSource":{`, `"expectedSource":{"build\u0049d":null,`},
		"duplicate selection":    {`"expected":{`, `"expected":{"vers\u0069on":null,`},
		"duplicate manifest":     {`"manifest":{`, `"manifest":{"build\u0049d":null,`},
		"source permission":      {`"expectedSource":{`, `"expectedSource":{"permission":true,`},
		"selection lease":        {`"appIdentity":{`, `"appIdentity":{"lease":{},`},
		"manifest profile":       {`"manifest":{`, `"manifest":{"profile":"/other",`},
		"missing source":         {`"expectedSource":`, `"oldSource":`},
		"null selection":         {want.Selection, "null"},
		"encoded manifest":       {string(want.Manifest), string(marshal(t, string(want.Manifest)))},
		"source stable":          {want.Source.Version, "0.1.0"},
		"source invalid":         {want.Source.Version, "0.1.0-owner.beta.01"},
		"source equal":           {want.Source.Version, want.Target.Version},
		"source newer":           {want.Source.Version, "0.2.0-owner.beta.10"},
		"source build case":      {want.Source.BuildID, strings.Repeat("A", 64)},
		"source digest length":   {want.Source.Digest, strings.Repeat("a", 63)},
		"source digest alphabet": {want.Source.Digest, strings.Repeat("g", 64)},
		"same build":             {want.Source.BuildID, want.Target.BuildID},
		"same digest":            {want.Source.Digest, want.Target.Digest},
		"selection build":        {want.Target.BuildID, strings.Repeat("4", 64)},
		"selection digest":       {want.Target.Digest, strings.Repeat("5", 64)},
		"manifest mismatch":      {want.Target.Digest + `","archiveSha256"`, strings.Repeat("6", 64) + `","archiveSha256"`},
		"unpublished":            {"legrch/farol", "legrch/farol-releases"},
		"identical directories":  {want.RecoveryParent, want.PrivateDirectory},
		"invalid UTF-8":          {"/scratch", "/scratch\xff"},
		"unpaired surrogate":     {"/scratch", `/scratch\ud800`},
	} {
		t.Run(name, func(t *testing.T) {
			changed := strings.Replace(frame, change[0], change[1], 1)
			if changed == frame {
				t.Fatal("missing mutation")
			}
			refuse(t, changed, want.Target.BuildID)
		})
	}
	for _, field := range []string{"replaceReady", "lease", "permission", "profile"} {
		t.Run(field, func(t *testing.T) {
			refuse(t, `{"`+field+`":{},`+frame[1:], want.Target.BuildID)
		})
	}
	for _, path := range []string{want.ArchivePath, want.PrivateDirectory, want.RecoveryParent} {
		t.Run(path, func(t *testing.T) {
			for _, bad := range []string{"", "/", "relative", "/a/../b", "/a//b", "/a/", `/a\u0000b`} {
				refuse(t, strings.Replace(frame, path, bad, 1), want.Target.BuildID)
			}
		})
	}
}
