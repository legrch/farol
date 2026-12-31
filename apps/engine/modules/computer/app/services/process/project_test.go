package process

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
)

func TestProjectWithoutAFilterIsUnavailable(t *testing.T) {
	h := newConnectorHarness(t)
	out, err := h.c.Project(context.Background(), ProjectQuery{Command: "git status"})
	if err != nil || out.Command != output.ProjectCommand("git status", nil) {
		t.Fatal("projection without a filter", out, err)
	}
}
