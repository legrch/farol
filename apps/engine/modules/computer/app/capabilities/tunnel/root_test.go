package tunnel

import "testing"

func TestEnvironmentNamesTheRootBeforeHostAdmission(t *testing.T) {
	c := New(Deps{})
	c.Place("root", named{})
	if got := c.Root(); got.Directory != "root" || got.Known {
		t.Fatal(got)
	}
}
