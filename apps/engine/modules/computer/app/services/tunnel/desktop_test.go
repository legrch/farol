package tunnel

import "testing"

func TestCurrentTunnelBeforeJoin(t *testing.T) {
	current := Current(func() *Service { return nil })
	if current.Running() || current.TunnelState().Running {
		t.Fatal("active before join")
	}
}

func TestEnvironmentNamesTheRootBeforeHostAdmission(t *testing.T) {
	a := Environment{Directory: "root", Directories: func() (string, string, bool) { return "", "", false }}
	if name, ok := a.Root(); name != "root" || ok {
		t.Fatal(name, ok)
	}
}
