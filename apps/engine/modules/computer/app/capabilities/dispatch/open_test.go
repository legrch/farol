package dispatch

import (
	"context"
	"errors"
	"slices"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestStartJoinsAndOpensTheTools(t *testing.T) {
	session, e, _ := started(t)
	if e.joined != "digest of file" || e.session.Launch.Opened.Execution.TaskID != "task" || e.session.Member != clientport.Member(tracked{e.member, session}) || e.session.Gate == nil {
		t.Fatal(e.joined, e.session)
	}
	if got := string(session.Tools()); got != "the tools" {
		t.Fatal(got)
	}
}

func TestAFailedStartLeavesNothingBehind(t *testing.T) {
	for _, c := range []struct {
		fails  string
		closed int
		left   int
	}{{"load", 0, 0}, {"open", 0, 0}, {"join", 1, 0}, {"tools", 1, 1}} {
		t.Run(c.fails, func(t *testing.T) {
			e, _, opener := opening(t, c.fails)
			if c.fails == "join" {
				e.join = errStep
			}
			if _, err := opener.Open(context.Background(), ""); !errors.Is(err, errStep) {
				t.Fatal(err)
			}
			if e.closed != c.closed || len(e.left) != c.left || slices.Contains(e.left, true) {
				t.Fatal(e.closed, e.left)
			}
		})
	}
}
