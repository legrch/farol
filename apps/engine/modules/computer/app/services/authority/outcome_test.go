package authority

import (
	"context"
	"testing"
)

func TestEveryAnswerShowsTheSettings(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	for _, got := range []Outcome{s.refused(ctx, codeInput), s.unknown(ctx, codeWrite), s.answer(ctx, Done, "")} {
		if got.Document != w.saved {
			t.Error(got.Status, "shows no settings")
		}
	}
	s.deps.Records = nil
	result, err := (Writer{Authority: s}).Change(ctx, ChangeCommand{Command: command(t, `{"kind":"computer.rename"}`)})
	if err != nil || result.Status != Refused || result.Code != codeUnavailable || result.Document != nil {
		t.Fatal(result, err)
	}
}
