package tunnel

import "testing"

func TestEnvironmentNamesTheRootBeforeHostAdmission(t *testing.T) {
	c := New(Deps{})
	c.Place("root", named{})
	if name, ok := c.Root(); name != "root" || ok {
		t.Fatal(name, ok)
	}
}
