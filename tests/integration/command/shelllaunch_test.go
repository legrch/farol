package command_test

import (
	"bytes"
	"testing"
)

// The metadata the packaged host writes is admitted by a serve of the same
// build, profile, host lifetime and child, and by no other. What each value
// becomes is shell.TestLaunchSharedHostProjection.
func TestShellLaunchSharedHostProjection(t *testing.T) {
	payload, args := serveShell(t)
	if code, diagnostics := serveChild(t, args, servePipe(t, payload, false)); code != 1 || diagnostics != serveRootRefused {
		t.Fatalf("serve = %d, %q", code, diagnostics)
	}
	for _, field := range []string{`"BuildID": "development"`, `"ProfileID": "fixture-profile"`, `"HostLifetimeID": "fixture-host"`, `"ChildLaunchID": "fixture-child"`} {
		crossed := bytes.Replace(payload, []byte(field), []byte(field[:len(field)-1]+`-other"`), 1)
		if bytes.Equal(crossed, payload) {
			t.Fatalf("the fixture has no %s", field)
		}
		if code, diagnostics := serveChild(t, args, servePipe(t, crossed, false)); code != 2 || diagnostics != serveShellInvalid {
			t.Fatalf("%s crossed: serve = %d, %q", field, code, diagnostics)
		}
	}
}
