package updater

import (
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

func TestSlotNamesTheInstalledBuildOfTheAction(t *testing.T) {
	source, target := release.HelperBuild{BuildID: "old"}, release.HelperBuild{BuildID: "new"}
	request := release.HelperRequest{Source: source, Target: target}
	for _, c := range []struct {
		action    string
		exchanges int
		want      release.HelperBuild
		known     bool
	}{
		{"apply", 0, source, true},
		{"apply", 1, target, true},
		{"apply", 2, source, true},
		{"rollback", 0, target, true},
		{"rollback", 1, source, true},
		{"recover", 1, release.HelperBuild{}, false},
		{"", 0, release.HelperBuild{}, false},
	} {
		request.Action = c.action
		if got, ok := Slot(request, c.exchanges); got != c.want || ok != c.known {
			t.Fatalf("%q after %d: %v %v", c.action, c.exchanges, got, ok)
		}
	}
}
