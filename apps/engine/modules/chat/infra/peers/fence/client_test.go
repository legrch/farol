package fence_test

import (
	"testing"

	"github.com/legrch/farol/tests/support/launchroot"
)

func TestANewLaunchRootHasNoStandingFence(t *testing.T) {
	client, err := launchroot.Fences(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if standing, err := client.Standing(t.Context()); err != nil || standing {
		t.Fatal(standing, err)
	}
}
