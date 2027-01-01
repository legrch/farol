package command

import (
	"context"
	"strings"
	"testing"
)

func TestReleaseLeavesTheOutputToTheStore(t *testing.T) {
	h, p, _ := capturedFixture(t)
	result, err := p.service.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p.shown, p.folder = "pwd", "/here"
	p.execution.Result = result
	h.c.release(p, "operation", strings.Repeat("c", 64), *result)
	kept := p.released
	if kept == nil || p.service != nil || p.execution.Result.Observation.Stdout != nil || kept.publication != strings.Repeat("c", 64) || len(kept.stdout) != 1 {
		t.Fatal("output was not released", kept)
	}
	if p.shown != "" || p.folder != "" {
		t.Fatal("confirmed cleanup kept the owner display")
	}
	if !p.hasService() || !p.Process().Released {
		t.Fatal("a released command lost its engine's fact")
	}
}
