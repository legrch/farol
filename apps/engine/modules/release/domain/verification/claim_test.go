package verification

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// The whole table of claims is tests/fixtures/release-extraction-cases.json, which
// infra/native/verification replays. Here is what it cannot say.

func TestNothingIsClaimedByWhatIsNoObject(t *testing.T) {
	for _, data := range []string{"", "null", "[]", "{", `{}`, `{"schema":7}`} {
		_, claims := Claims([]byte(data), selection.Manifest{})
		_, digest := CoreDigest([]byte(data))
		if claims || digest || CoreClaims([]byte(data), []byte(data), selection.Manifest{}) || Measured([]byte(data), selection.Manifest{}) || Extracted([]byte(data), "/app", "/artifact") {
			t.Errorf("%q claims something", data)
		}
	}
}

func TestExtractedNamesBothPaths(t *testing.T) {
	output := []byte(`{"appPath":"/x/Farol.app","artifactPath":"/x/artifact.json"}`)
	if !Extracted(output, "/x/Farol.app", "/x/artifact.json") || Extracted(output, "/y/Farol.app", "/x/artifact.json") || Extracted(output, "/x/Farol.app", "/y/artifact.json") {
		t.Fatal("the paths are not compared")
	}
}

func TestADeclarationIsRepeatedInItsOwnOrder(t *testing.T) {
	core := []byte("{ \"a\": 1, \"b\": \"<\" }\n")
	for manifest, want := range map[string]bool{
		`{"core":{"a":1,"b":"<"}}`: true, `{"core":{"b":"<","a":1}}`: false, `{"core":null}`: false, `{}`: false,
	} {
		if embeds([]byte(manifest), core) != want {
			t.Errorf("%s: %t", manifest, !want)
		}
	}
}

func TestChannel(t *testing.T) {
	if Channel(selection.OwnerBeta) != "github-owner-beta" || Channel(selection.Stable) != "github-stable" {
		t.Fatal("another name for a channel")
	}
}

func TestWhatASignedPackageClaims(t *testing.T) {
	const team = "TESTTEAM00"
	data, err := os.ReadFile("../../../../../../tests/fixtures/release-signed-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var written struct{ Submission string }
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatal(err)
	}
	m := selection.Manifest{Product: "Farol", BundleID: signature.BundleID, Version: "1.0.1", Channel: selection.Stable, Signing: "developer-id", Notarized: true, TeamID: team}
	unsigned := m
	unsigned.Signing, unsigned.Notarized, unsigned.TeamID = "unsigned", false, ""
	signing := map[string]any{
		"kind": "developer-id", "teamId": team, "identifier": signature.BundleID, "runtimeBytes": "signed-vendor-derivative",
		"derivativeSha256": strings.Repeat("a", 64), "notarySubmissionId": written.Submission,
	}
	claims := func(m selection.Manifest, schema int, signing map[string]any) bool {
		data, err := json.Marshal(map[string]any{
			"schema": schema, "product": m.Product, "bundleId": m.BundleID, "version": m.Version, "buildVersion": "", "sourceCommit": "", "sourceTreeDigest": "",
			"buildId": "", "artifactSha256": "", "sourceDirty": false, "notarized": m.Notarized, "updateChannel": "github-stable", "signing": signing,
		})
		if err != nil {
			t.Fatal(err)
		}
		core, ok := Claims(data, m)
		if ok && core != (schema >= 7) {
			t.Errorf("generation %d has an engine: %t", schema, core)
		}
		return ok
	}
	plain := map[string]any{"kind": "unsigned"}
	if !claims(m, 8, signing) || claims(m, 7, signing) || !claims(unsigned, 7, plain) || !claims(unsigned, 6, plain) || claims(unsigned, 8, plain) {
		t.Error("the eighth generation is not the signed one")
	}
	for member, value := range map[string]any{
		"kind": "ad-hoc", "teamId": "OTHERTEAM0", "identifier": "io.github.legrch.other", "runtimeBytes": "vendor",
		"derivativeSha256": "aa", "notarySubmissionId": "none", "extra": true,
	} {
		changed := maps.Clone(signing)
		changed[member] = value
		if claims(m, 8, changed) {
			t.Errorf("%s = %v is claimed", member, value)
		}
		changed = maps.Clone(signing)
		delete(changed, member)
		if member != "extra" && claims(m, 8, changed) {
			t.Errorf("claimed without %s", member)
		}
	}
	measured := func(team string) bool {
		return Measured([]byte(`{"product":"Farol","bundleId":"io.github.legrch.farol","version":"1.0.1","buildVersion":"","buildId":"","sourceCommit":"","sourceTreeDigest":"","artifactSha256":"","updateChannel":"`+Channel(m.Channel)+`","signing":"developer-id","notarized":true`+team+`}`), m)
	}
	if !measured(`,"teamId":"TESTTEAM00"`) || measured("") || measured(`,"teamId":"OTHERTEAM0"`) {
		t.Error("the measured team is not the one of the release")
	}
}

func TestCoreExecutable(t *testing.T) {
	m := selection.Manifest{Product: "Farol", BundleID: "bundle", Version: "1", BuildID: "build", SourceCommit: "commit", SourceTreeDigest: "tree", Platform: "darwin", Arch: "arm64"}
	binaryHash := strings.Repeat("a", 64)
	core := map[string]any{
		"schema": "farol-core-artifact/1",
		"build":  map[string]any{"buildId": m.BuildID, "sourceSHA": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "platform": map[string]any{"goos": m.Platform, "goarch": m.Arch}},
		"binary": map[string]any{"path": "farol-backend", "size": 1234, "sha256": binaryHash},
	}
	manifest := map[string]any{
		"schema": 4, "sourceMode": "head-exact", "inputExact": true, "dirty": false, "inputLedgerSha256": strings.Repeat("b", 64),
		"product": m.Product, "bundleId": m.BundleID, "version": m.Version, "buildId": m.BuildID, "sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest,
		"entries": []string{"core-artifact.json", "farol-backend"}, "entrySha256": map[string]any{"core-artifact.json": strings.Repeat("c", 64), "farol-backend": binaryHash}, "core": core,
	}
	encode := func(value any) []byte {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	check := func(t *testing.T, want bool) {
		t.Helper()
		manifestBytes, coreBytes := encode(manifest), encode(core)
		got, ok := CoreExecutable(manifestBytes, coreBytes, m)
		if ok != want || CoreClaims(manifestBytes, coreBytes, m) != want || (want && got != (Binary{Digest: binaryHash, Size: 1234})) || (!want && got != (Binary{})) {
			t.Fatalf("CoreExecutable = %+v, %t; want admitted %t", got, ok, want)
		}
	}
	check(t, true)
	binary := core["binary"].(map[string]any)
	build := core["build"].(map[string]any)
	platform := build["platform"].(map[string]any)
	for _, tc := range []struct {
		name   string
		target map[string]any
		key    string
		value  any
	}{
		{"size", binary, "size", 63}, {"digest", binary, "sha256", strings.Repeat("d", 64)},
		{"buildId", build, "buildId", "different"}, {"arch", platform, "goarch", "amd64"}, {"dirty", manifest, "dirty", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := tc.target[tc.key]
			tc.target[tc.key] = tc.value
			defer func() { tc.target[tc.key] = old }()
			check(t, false)
		})
	}
}

func TestDescribesOnlyTheRunningBuild(t *testing.T) {
	running := release.Build{Version: "0.5.35", BuildID: strings.Repeat("a", 64), Digest: strings.Repeat("d", 64)}
	whole := map[string]any{"product": "Farol", "bundleId": "io.github.legrch.farol", "version": running.Version, "buildId": running.BuildID,
		"sourceCommit": strings.Repeat("c", 40), "sourceTreeDigest": strings.Repeat("e", 64)}
	bytesOf := func(m map[string]any) []byte { data, _ := json.Marshal(m); return data }
	if m, ok := Describes(bytesOf(whole), running, "darwin", "arm64"); !ok || m.ArtifactSha256 != running.Digest || m.BuildID != running.BuildID || m.Version != running.Version || m.Platform != "darwin" || m.Arch != "arm64" {
		t.Fatalf("%+v %v", m, ok)
	}
	for name := range whole {
		for _, value := range []any{nil, 7, "", "other"} {
			changed := maps.Clone(whole)
			changed[name] = value
			identity := name == "version" || name == "buildId"
			if _, ok := Describes(bytesOf(changed), running, "darwin", "arm64"); ok && (value != "other" || identity) {
				t.Errorf("%s = %v describes the build", name, value)
			}
		}
	}
	for _, other := range []release.Build{{}, {Version: running.Version, BuildID: running.BuildID}, {Version: "0.5.36", BuildID: running.BuildID, Digest: running.Digest}} {
		if _, ok := Describes(bytesOf(whole), other, "darwin", "arm64"); ok {
			t.Errorf("describes %+v", other)
		}
	}
}
