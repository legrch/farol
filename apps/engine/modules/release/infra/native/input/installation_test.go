package input_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
)

// These are wire observations only. Decoding cannot establish physical ownership.
func installationRequest(t *testing.T) (string, updater.Installation) {
	t.Helper()
	m := selection.Manifest{
		Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta,
		Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.2.0-owner.beta.1", BuildVersion: "15",
		SourceCommit: strings.Repeat("c", 40), SourceTreeDigest: strings.Repeat("d", 64),
		BuildID: strings.Repeat("b", 64), ArtifactSha256: strings.Repeat("e", 64), ArchiveSha256: strings.Repeat("f", 64),
		ArchiveName: "Farol-0.2.0-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123,
		Platform: "darwin", Arch: "arm64", Signing: "unsigned",
	}
	approved := selection.Running{Artifact: m.ArtifactSha256, SourceCommit: m.SourceCommit, SourceTreeDigest: m.SourceTreeDigest}
	approved.Version, approved.BuildVersion, approved.BuildID, approved.Channel = m.Version, m.BuildVersion, m.BuildID, selection.OwnerBeta
	want := updater.Installation{
		Source:  release.Build{Version: "0.1.0-owner.beta.9", BuildID: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64)},
		Target:  release.Build{Version: m.Version, BuildID: m.BuildID, Digest: m.ArtifactSha256},
		AppPath: "/selection/Farol.app", ArtifactFile: "/selection/artifact.json", ArchivePath: "/archive/" + m.ArchiveName, RecoveryParent: "/recovery",
		Approved: approved, Manifest: []byte(strings.Replace(string(marshal(t, m)), "{", "{\n\t", 1)),
	}
	source := marshal(t, map[string]string{"version": want.Source.Version, "buildId": want.Source.BuildID, "digest": want.Source.Digest})
	expected := marshal(t, map[string]string{
		"version": m.Version, "buildVersion": m.BuildVersion, "buildId": m.BuildID,
		"sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "artifactSha256": m.ArtifactSha256,
	})
	return `{"artifactFile":"/selection/artifact.json","appPath":"/selection/Farol.app","expected":` + string(expected) +
		`,"expectedSource":` + string(source) + `,"archivePath":"` + want.ArchivePath + `","manifest":` + string(want.Manifest) + `,"recoveryParent":"/recovery"}`, want
}

func TestDecodeInstallation(t *testing.T) {
	request, want := installationRequest(t)
	raw := []byte(request + strings.Repeat(" ", updater.InstallationLimit-len(request)))
	got, err := native.DecodeInstallation(raw, want.Target.BuildID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected installation: %+v / %v", got, err)
	}
}

func TestDecodeInstallationRefusesWithItsCode(t *testing.T) {
	request, want := installationRequest(t)
	refuse := func(t *testing.T, raw, buildID string, code delivery.Code) {
		t.Helper()
		got, err := native.DecodeInstallation([]byte(raw), buildID)
		var failure *delivery.Failure
		if !errors.As(err, &failure) || failure.Code != code || failure.Unknown || !reflect.DeepEqual(got, updater.Installation{}) {
			t.Fatalf("got %+v / %v, want %s", got, err, code)
		}
	}
	refuse(t, request, want.Source.BuildID, delivery.IdentitiesInvalid)
	refuse(t, request+strings.Repeat(" ", updater.InstallationLimit+1-len(request)), want.Target.BuildID, delivery.ArgumentsInvalid)
	refuse(t, request+" {}", want.Target.BuildID, delivery.ArgumentsInvalid)
	refuse(t, "", want.Target.BuildID, delivery.ArgumentsInvalid)
	for name, change := range map[string]struct {
		from, to string
		code     delivery.Code
	}{
		"replacement of an offer":  {`{"artifactFile"`, `{"replaceReady":{"id":"x"},"artifactFile"`, delivery.ReplaceReadyUnsupported},
		"no replacement":           {`{"artifactFile"`, `{"replaceReady":null,"artifactFile"`, delivery.ReplaceReadyUnsupported},
		"unknown member":           {`{"artifactFile"`, `{"home":"/other","artifactFile"`, delivery.ArgumentsInvalid},
		"named lock":               {`{"artifactFile"`, `{"lease":{},"artifactFile"`, delivery.ArgumentsInvalid},
		"member of another case":   {`"recoveryParent"`, `"recoveryparent"`, delivery.ArgumentsInvalid},
		"duplicate root":           {`{"artifactFile":`, `{"artifact\u0046ile":null,"artifactFile":`, delivery.ArgumentsInvalid},
		"duplicate source":         {`"expectedSource":{`, `"expectedSource":{"build\u0049d":null,`, delivery.ArgumentsInvalid},
		"duplicate expected":       {`"expected":{`, `"expected":{"vers\u0069on":null,`, delivery.ArgumentsInvalid},
		"source permission":        {`"expectedSource":{`, `"expectedSource":{"permission":true,`, delivery.ArgumentsInvalid},
		"missing source":           {`"expectedSource":`, `"oldSource":`, delivery.ArgumentsInvalid},
		"another application name": {"/selection/Farol.app", "/selection/Other.app", delivery.ArgumentsInvalid},
		"another artifact name":    {"/selection/artifact.json", "/selection/other.json", delivery.ArgumentsInvalid},
		"invalid UTF-8":            {"/recovery", "/recovery\xff", delivery.ArgumentsInvalid},
		"unpaired surrogate":       {"/recovery", `/recovery\ud800`, delivery.ArgumentsInvalid},
		"duplicate manifest":       {`"manifest":{`, `"manifest":{"build\u0049d":null,`, delivery.ManifestInvalid},
		"manifest profile":         {`"manifest":{`, `"manifest":{"profile":"/other",`, delivery.ManifestInvalid},
		"encoded manifest":         {string(want.Manifest), string(marshal(t, string(want.Manifest))), delivery.ManifestInvalid},
		"unpublished":              {"legrch/farol", "legrch/farol-releases", delivery.ManifestInvalid},
		"source stable":            {want.Source.Version, "0.1.0", delivery.IdentitiesInvalid},
		"source equal":             {want.Source.Version, want.Target.Version, delivery.IdentitiesInvalid},
		"source newer":             {want.Source.Version, "0.2.0-owner.beta.10", delivery.IdentitiesInvalid},
		"source build case":        {want.Source.BuildID, strings.Repeat("A", 64), delivery.IdentitiesInvalid},
		"source digest length":     {want.Source.Digest, strings.Repeat("a", 63), delivery.IdentitiesInvalid},
		"same build":               {want.Source.BuildID, want.Target.BuildID, delivery.IdentitiesInvalid},
		"same digest":              {want.Source.Digest, want.Target.Digest, delivery.IdentitiesInvalid},
		"selection build":          {want.Target.BuildID, strings.Repeat("4", 64), delivery.IdentitiesInvalid},
		"manifest mismatch":        {want.Target.Digest + `","archiveSha256"`, strings.Repeat("6", 64) + `","archiveSha256"`, delivery.IdentitiesInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			changed := strings.Replace(request, change.from, change.to, 1)
			if changed == request {
				t.Fatal("missing mutation")
			}
			refuse(t, changed, want.Target.BuildID, change.code)
		})
	}
	for _, path := range []string{want.AppPath, want.ArtifactFile, want.ArchivePath, want.RecoveryParent} {
		for _, bad := range []string{"", "/", "relative", "/a/../b", "/a//b", "/a/", `/a\u0000b`} {
			refuse(t, strings.Replace(request, `"`+path+`"`, `"`+bad+`"`, 1), want.Target.BuildID, delivery.ArgumentsInvalid)
		}
	}
}
