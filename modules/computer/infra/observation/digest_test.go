package observation

import (
	"testing"

	observation "github.com/legrch/farol/modules/computer/domain/observation"
)

// Retained observation digests are compared across builds, so the bytes are pinned.
func TestDigestIsStableAndSeparatesValues(t *testing.T) {
	empty, err := (Digester{}).Digest(observation.Observation{})
	if err != nil || empty != "b65cdca60a9f9781f779909683b5f1bd6778dcf92cc18b84f2d352021c81f427" {
		t.Fatal(empty, err)
	}
	changed := observation.Observation{}
	changed.Evidence.FileID = "1"
	other, err := (Digester{}).Digest(changed)
	if err != nil || other == empty || len(other) != 64 {
		t.Fatal(other, err)
	}
}
