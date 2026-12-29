package process

import (
	"context"
	"testing"
)

func TestProjectWithoutAFilterIsUnavailable(t *testing.T) {
	h := newConnectorHarness(t)
	out, err := h.c.Project(context.Background(), ProjectQuery{Command: "git status"})
	if err != nil || out.Command != ProjectAuditCommand("git status", nil) {
		t.Fatal("projection without a filter", out, err)
	}
}
