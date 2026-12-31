package folder

import (
	"testing"
)

func TestOnlyARootWhoseReadWasLeftHangs(t *testing.T) {
	_, s := opened(t, "ready")
	s.left[&reading{root: hungRoot}] = true
	if !s.Hangs(hungRoot) || s.Hangs("/farol-folders/b") {
		t.Fatal(s.left)
	}
}
