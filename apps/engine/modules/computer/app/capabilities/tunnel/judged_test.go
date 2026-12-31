package tunnel

import (
	"testing"
)

func TestTheNamedJudgeIsAnswered(t *testing.T) {
	s := serve(t)
	if s.Judged() != s.judge {
		t.Fatal(s.Judged())
	}
}
