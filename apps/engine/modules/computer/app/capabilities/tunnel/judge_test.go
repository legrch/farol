package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestNobodyIsAskedOnceTheJudgeIsTakenAway(t *testing.T) {
	s := serve(t)
	s.Judge(nil)
	if got := s.check("run"); got.Refused != tunnel.CodeUnjudged || len(s.judge.asked) != 0 {
		t.Fatal(got, s.judge.asked)
	}
}
