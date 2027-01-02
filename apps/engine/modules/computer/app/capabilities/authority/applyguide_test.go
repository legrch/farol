package authority

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
)

func TestGuideUsesOnlyMatchingOwnerCommands(t *testing.T) {
	s, w := open(t)
	s.deps.Observer = observations(func(string) { t.Fatal("unchanged identity") })
	generation := uint64(9)
	for _, row := range []struct {
		step    access.Step
		kind    string
		command string
		input   string
	}{
		{access.Step{
			Kind:        "access",
			WorkspaceID: "w",
			Value:       "write",
		}, "access", "computer.update-access", `{"workspaceId":"w","access":"write"}`},
		{access.Step{
			Kind:  "policy",
			Value: "",
		}, "policy", "computer.update-file-policy", `{"filePolicy":""}`},
		{access.Step{
			Kind:  "policy",
			Value: "approved-roots-v1",
		}, "policy", "computer.update-file-policy", `{"filePolicy":"approved-roots-v1"}`},
		{access.Step{
			Kind:  "commands",
			Value: "workspace",
		}, "commands", "computer.update-commands", `{"commands":"workspace"}`},
		{access.Step{
			Kind:        "git",
			WorkspaceID: "w",
			Value:       "false",
		}, "history", "computer.update-git-history", `{"workspaceId":"w","approved":false}`},
		{access.Step{
			Kind:        "git",
			WorkspaceID: "w",
			Value:       "true",
		}, "history", "computer.update-git-history", `{"workspaceId":"w","approved":true}`},
	} {
		row.step.Generation = &generation
		asked, ok := s.request(row.step)
		if !ok || asked.Change == nil || asked.Change.Generation != &generation || asked.Change.Kind != row.kind || string(asked.Change.Input) != row.input || asked.Command != `{"kind":"`+row.command+`",`+row.input[1:] {
			t.Fatal(row.step, asked)
		}
		if _, _, ok := s.read(t.Context(), asked, &ApplyResult{}); !ok {
			t.Fatal(asked)
		}
	}
	revision := uint64(12)
	full, ok := s.request(access.Step{
		Kind:       "commands",
		Value:      "full",
		Generation: &generation,
		Revision:   &revision,
	})
	if !ok || full.Change.Revision != &revision || full.Change.Generation != &generation || full.Change.ReduceOnly {
		t.Fatal("lost the conditions of Full access")
	}
	withdraw, ok := s.request(access.Step{
		Kind:  "commands",
		Value: "workspace",
	})
	if !ok || !withdraw.Change.ReduceOnly || withdraw.Change.Generation != nil {
		t.Fatal("an unbound withdrawal could become a grant")
	}
	ctx := context.Background()
	if got := s.ApplyGuide(ctx, access.Step{
		Kind:        "verify",
		WorkspaceID: "w",
		CheckID:     "c",
		Generation:  &generation,
	}); got.Status != "done" || len(w.verified) != 1 || w.verified[0].WorkspaceID != "w" || w.verified[0].CheckID != "c" || w.verified[0].Generation != &generation {
		t.Fatal(got, w.verified)
	}
	if got := s.ApplyGuide(ctx, access.Step{
		Kind:  "commands",
		Value: "workspace",
	}); got.Status != "unknown" || got.Code != "LOST" {
		t.Fatal(got)
	}
	for _, step := range []access.Step{{Kind: "git", Value: "yes"}, {Kind: "start"}} {
		if got := s.ApplyGuide(ctx, step); got.Status != "refused" {
			t.Fatal(got)
		}
	}
}

func TestGuideReportsOnlyObservedDrift(t *testing.T) {
	var lines []string
	g := New(Deps{Observer: observations(func(line string) { lines = append(lines, line) })})
	g.report("same")
	g.report("device-renumbered")
	g.report("different-object")
	g.report("other")
	if len(lines) != 2 || lines[0] != `FAROL_WORKSPACE_ROOT_OBSERVED:{"drift":"device-renumbered"}` || lines[1] != `FAROL_WORKSPACE_ROOT_OBSERVED:{"drift":"different-object"}` {
		t.Fatal(lines)
	}
}
