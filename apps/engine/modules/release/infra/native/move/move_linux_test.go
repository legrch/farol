//go:build linux && farol_linux_desk

package move

import "testing"

func TestTheDeskBuildCanMove(t *testing.T) {
	if _, ok := productionBackend().(deskBackend); !ok {
		t.Fatal("the desk build has no backend")
	}
}
