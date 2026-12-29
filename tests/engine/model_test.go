//go:build darwin || linux

package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestModelRollback(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	target := filepath.Join(filepath.Dir(fx.state), "farol-private", "codex-home", "config.toml")
	must(t, os.MkdirAll(filepath.Dir(target), 0700))
	const text = "owner = 1\r\n\n# BEGIN FAROL MANAGED BLOCK — do not edit by hand\nx = 1\n# END FAROL MANAGED BLOCK\n"
	must(t, os.WriteFile(target, []byte(text), 0600))
	fx.wrap = func(_ *testing.T, c *exec.Cmd) func() {
		c.Args = append(c.Args, "--build-environment=dev")
		return func() {}
	}
	e := fx.start(t)
	const name = "task.model.rollback"
	answer := data[wire.TaskModelRolledBack](t, "TaskModelRolledBack", e.ok(name, wire.Empty{}, "rollback"))
	if answer.Status != "done" || !*answer.ProviderBlockRestored || *answer.ProviderSelectionRestored {
		t.Fatal(answer)
	}
	owner, err := os.ReadFile(target)
	if err != nil || string(owner) != "owner = 1\r\n" {
		t.Fatalf("%q %v", owner, err)
	}
	must(t, os.WriteFile(target, []byte(text), 0600))
	if got := e.call(name, wire.Empty{}, "rollback"); got.Status != "unknown" {
		t.Fatal(got.Status)
	}
	same, err := os.ReadFile(target)
	if err != nil || string(same) != text {
		t.Fatal("replayed rollback", err)
	}
	e.stop(t)
}
