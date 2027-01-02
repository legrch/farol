package walk

import (
	"slices"
	"testing"

	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestComponentsRefusesWhatLeavesTheRoot(t *testing.T) {
	parts, err := Components("a/b", false, false)
	if err != nil || !slices.Equal(parts, []string{"a", "b"}) || !Under([]string{"A"}, parts) || Under(parts, []string{"a"}) {
		t.Fatal(parts, err)
	}
	for _, value := range []string{"", ".", "..", "a/../b", "/a", "a/", "a\\b"} {
		_, err := Components(value, false, false)
		rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
	}
}
