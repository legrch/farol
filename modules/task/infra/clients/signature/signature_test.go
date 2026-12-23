package signature

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/domain/codex"
)

const openai = `-R=anchor apple generic and certificate leaf[subject.OU] = "2DC432GLL2"`

func TestInspectAsksTheSameThreeQuestions(t *testing.T) {
	var asked [][]string
	var bounds []time.Duration
	tool := Codesign{run: func(ctx context.Context, arguments []string) (string, bool) {
		until, ok := ctx.Deadline()
		if !ok {
			t.Fatal("unbounded run")
		}
		bounds = append(bounds, time.Until(until))
		asked = append(asked, slices.Clone(arguments))
		return "Identifier=x\nTeamIdentifier=2DC432GLL2\n", true
	}}
	got := tool.Inspect(context.Background(), "/c/codex")
	want := [][]string{
		{"--verify", "--strict", "/c/codex"},
		{"--verify", "--strict", openai, "/c/codex"},
		{"-dv", "--verbose=2", "/c/codex"},
	}
	if !slices.EqualFunc(asked, want, slices.Equal[[]string]) {
		t.Fatal(asked)
	}
	for _, bound := range bounds {
		if bound > limit || limit != 5*time.Second {
			t.Fatal(bound)
		}
	}
	if got != (codex.Inspection{Verified: true, Trusted: true, Team: "2DC432GLL2"}) {
		t.Fatal(got)
	}
}

func TestARunThatDidNotSucceedProvesNothing(t *testing.T) {
	failing := Codesign{run: func(context.Context, []string) (string, bool) { return "TeamIdentifier=2DC432GLL2\n", false }}
	if got := failing.Inspect(context.Background(), "/c"); got != (codex.Inspection{}) {
		t.Fatal(got)
	}
}

func TestAFirstRunThatTimedOutEndsTheQuestions(t *testing.T) {
	asked := 0
	// The answer comes only after the bound, and claims success.
	hanging := Codesign{run: func(ctx context.Context, _ []string) (string, bool) {
		asked++
		<-ctx.Done()
		return "TeamIdentifier=2DC432GLL2\n", true
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if got := hanging.Inspect(ctx, "/c"); got != (codex.Inspection{}) || asked != 1 {
		t.Fatal(got, asked)
	}
}

func TestOnlyTheTeamLineNamesATeam(t *testing.T) {
	for output, want := range map[string]string{
		"TeamIdentifier=not set\n":               "",
		"Authority=TeamIdentifier=2DC432GLL2\n":  "",
		"Identifier=x\nTeamIdentifier= OTHER \n": "OTHER",
		strings.Repeat("x", 100):                 "",
	} {
		tool := Codesign{run: func(_ context.Context, arguments []string) (string, bool) {
			return output, arguments[0] == "-dv"
		}}
		if got := tool.Inspect(context.Background(), "/c"); got.Team != want || got.Trusted || got.Verified {
			t.Errorf("%q: %+v", output, got)
		}
	}
}
