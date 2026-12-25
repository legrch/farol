package verification

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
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
