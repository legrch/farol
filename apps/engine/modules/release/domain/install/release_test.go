package install

import (
	"bytes"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

func TestParseManifestKeepsTheExactBytes(t *testing.T) {
	data := append(manifestJSON(t, nil), '\n')
	m, err := ParseManifest(data, signature.Pin{})
	if err != nil {
		t.Fatal(err)
	}
	want := Manifest{Schema: "farol.github-release/1", Repository: "legrch/farol", Version: "0.5.20", BuildVersion: "76", Platform: "darwin", Arch: "arm64", ArtifactSha256: strings.Repeat("d", 64), BuildID: strings.Repeat("c", 64)}
	raw := m.Raw
	m.Raw = nil
	if m.Schema != want.Schema || m.Repository != want.Repository || m.Version != want.Version || m.BuildVersion != want.BuildVersion || m.Platform != want.Platform || m.Arch != want.Arch || m.ArtifactSha256 != want.ArtifactSha256 || m.BuildID != want.BuildID || !bytes.Equal(raw, data) {
		t.Fatalf("manifest = %+v raw=%q", m, raw)
	}
	data[0] = ' '
	if raw[0] != '{' {
		t.Fatal("manifest bytes are shared with the caller")
	}
}

func TestParseManifestRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"schema", func(v map[string]any) { v["schema"] = "farol.github-release/2" }},
		{"repository", func(v map[string]any) { v["repository"] = "legrch/farol-releases" }},
		{"platform", func(v map[string]any) { v["platform"] = "linux" }},
		{"arch", func(v map[string]any) { v["arch"] = "x86_64" }},
		{"channel", func(v map[string]any) { v["channel"] = "owner-beta" }},
		{"short artifact", func(v map[string]any) { v["artifactSha256"] = strings.Repeat("d", 63) }},
		{"upper artifact", func(v map[string]any) { v["artifactSha256"] = strings.Repeat("D", 64) }},
		{"non-hex build", func(v map[string]any) { v["buildId"] = strings.Repeat("g", 64) }},
		{"two-part version", func(v map[string]any) { v["version"] = "0.5" }},
		{"prefixed version", func(v map[string]any) { v["version"] = "v0.5.20" }},
		{"padded version", func(v map[string]any) { v["version"] = "0.05.20" }},
		{"missing build version", func(v map[string]any) { delete(v, "buildVersion") }},
		{"zero build version", func(v map[string]any) { v["buildVersion"] = "0" }},
		{"padded build version", func(v map[string]any) { v["buildVersion"] = "076" }},
		{"long build version", func(v map[string]any) { v["buildVersion"] = "1000000000" }},
		{"numeric build version", func(v map[string]any) { v["buildVersion"] = 76 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseManifest(manifestJSON(t, tc.change), signature.Pin{}); code(err) != "INSTALL_MANIFEST_INVALID" {
				t.Fatalf("error = %v", err)
			}
		})
	}
	if _, err := ParseManifest([]byte("{"), signature.Pin{}); code(err) != "INSTALL_MANIFEST_INVALID" {
		t.Fatalf("malformed JSON: %v", err)
	}
	// The first read admits a manifest without the full published fields.
	if _, err := ParseManifest(manifestJSON(t, func(v map[string]any) { delete(v, "product") }), signature.Pin{}); err != nil {
		t.Fatalf("partial manifest refused at the first read: %v", err)
	}
}

func TestManifestValues(t *testing.T) {
	values, valid := ManifestValues(manifestJSON(t, nil), false, signature.Pin{})
	if !valid || values["version"] != "0.5.20" || values["buildVersion"] != "76" || values["buildId"] != strings.Repeat("c", 64) || values["artifactSha256"] != strings.Repeat("d", 64) || values["sourceCommit"] != strings.Repeat("a", 40) || values["sourceTreeDigest"] != strings.Repeat("b", 64) {
		t.Fatalf("complete manifest refused: %v %v", valid, values)
	}
	retained := manifestJSON(t, func(v map[string]any) { v["repository"] = "legrch/farol-releases" })
	if _, valid := ManifestValues(retained, false, signature.Pin{}); valid {
		t.Fatal("retained repository admitted for a new installation")
	}
	if _, valid := ManifestValues(retained, true, signature.Pin{}); !valid {
		t.Fatal("retained repository refused where it is allowed")
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"missing product", func(v map[string]any) { delete(v, "product") }},
		{"unknown field", func(v map[string]any) { v["notes"] = "x" }},
		{"product", func(v map[string]any) { v["product"] = "Farol Dev" }},
		{"bundle", func(v map[string]any) { v["bundleId"] = "io.github.legrch.farol.dev" }},
		{"archive name", func(v map[string]any) { v["archiveName"] = "Farol-0.5.21-darwin-arm64.zip" }},
		{"archive size", func(v map[string]any) { v["archiveSize"] = 0 }},
		{"large archive", func(v map[string]any) { v["archiveSize"] = 2147483649 }},
		{"notarized", func(v map[string]any) { v["notarized"] = true }},
		{"dirty source", func(v map[string]any) { v["sourceDirty"] = true }},
		{"signing", func(v map[string]any) { v["signing"] = "developer-id" }},
		{"short source commit", func(v map[string]any) { v["sourceCommit"] = strings.Repeat("a", 39) }},
		{"string notarized", func(v map[string]any) { v["notarized"] = "false" }},
		{"numeric version", func(v map[string]any) { v["version"] = 5 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, valid := ManifestValues(manifestJSON(t, tc.change), false, signature.Pin{}); valid {
				t.Fatal("manifest admitted")
			}
		})
	}
}

func TestValuesAgreeWithTheParsedManifest(t *testing.T) {
	m, err := ParseManifest(manifestJSON(t, nil), signature.Pin{})
	if err != nil {
		t.Fatal(err)
	}
	if values, ok := Values(m, signature.Pin{}); !ok || values["sourceCommit"] != strings.Repeat("a", 40) {
		t.Fatalf("consistent manifest refused: %v", values)
	}
	for _, change := range []func(*Manifest){
		func(m *Manifest) { m.Version = "0.5.21" },
		func(m *Manifest) { m.BuildVersion = "77" },
		func(m *Manifest) { m.BuildID = strings.Repeat("0", 64) },
		func(m *Manifest) { m.ArtifactSha256 = strings.Repeat("0", 64) },
		func(m *Manifest) { m.Raw = manifestJSON(t, func(v map[string]any) { delete(v, "product") }) },
	} {
		changed := m
		change(&changed)
		if _, ok := Values(changed, signature.Pin{}); ok {
			t.Fatalf("inconsistent manifest admitted: %+v", changed)
		}
	}
}

func TestVersions(t *testing.T) {
	for _, v := range []string{"0.0.0", "0.5.20", "10.0.1"} {
		if !StableVersion(v) {
			t.Fatalf("%q refused", v)
		}
	}
	for _, v := range []string{"", "1", "1.2", "1.2.3.4", "01.2.3", "1.2.x", "-1.2.3", "+1.2.3", "1.2.3-beta"} {
		if StableVersion(v) {
			t.Fatalf("%q admitted", v)
		}
	}
	for _, tc := range []struct {
		value string
		want  bool
	}{{"1", true}, {"999999999", true}, {"0", false}, {"01", false}, {"1000000000", false}, {"", false}, {"+1", false}} {
		if BuildVersion(tc.value) != tc.want {
			t.Fatalf("BuildVersion(%q) != %t", tc.value, tc.want)
		}
	}
	for _, tc := range []struct {
		a, b string
		want int
		ok   bool
	}{{"0.5.20", "0.5.20", 0, true}, {"0.5.9", "0.5.20", -1, true}, {"1.0.0", "0.9.9", 1, true}, {"1.0", "1.0.0", 0, false}} {
		if got, ok := CompareVersion(tc.a, tc.b); got != tc.want || ok != tc.ok {
			t.Fatalf("CompareVersion(%q, %q) = %d, %t", tc.a, tc.b, got, ok)
		}
	}
	if !digest.Valid(strings.Repeat("a", 64)) || digest.Valid(strings.Repeat("A", 64)) || digest.Valid(strings.Repeat("a", 63)) || digest.Valid(strings.Repeat("g", 64)) {
		t.Fatal("digest rule changed")
	}
}
