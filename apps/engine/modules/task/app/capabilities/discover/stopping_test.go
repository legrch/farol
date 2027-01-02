package discover

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// standing is a program whose proofs stand together, as a probe reads them.
func standing(digest string) *program {
	out := proven(digest)
	out.proof.Followup.BaseSchemaSHA256, out.proof.Interrupt.BaseSchemaSHA256 = "s", "s"
	return out
}

// A program that can be stopped but not started unattended is taken for a stop
// and for nothing else, whichever was asked first.
func TestStoppingTakesWhatSelectRefusesInEitherOrder(t *testing.T) {
	lacks := codex.Witness{Code: "LACKING"}
	for _, stopFirst := range []bool{true, false} {
		file := standing("a")
		file.proof.Message, file.proof.Unattended = lacks, lacks
		s := agents(&machine{files: map[string]*program{npm: file}}, npm)
		stop := func() {
			got, err := s.Stopping(context.Background(), codex.Expected{})
			if err != nil || got.Path != npm {
				t.Fatal(stopFirst, got, err)
			}
		}
		if stopFirst {
			stop()
		}
		if got := resolved(t, s, codex.Expected{}); got != lacks.Code {
			t.Fatal("started over what only stops", stopFirst, got)
		}
		stop()
		// The saved one takes the same way.
		if got, err := s.Stopping(context.Background(), codex.Expected{
			Path:   npm,
			SHA256: "a",
		}); err != nil || got.Path != npm {
			t.Fatal(stopFirst, got, err)
		}
	}
}

func TestStoppingRefusesAProgramWithoutTheInterruptAsSelectDoes(t *testing.T) {
	lacks := codex.Witness{Code: codex.InterruptLacking}
	file := standing("a")
	file.proof.Interrupt = lacks
	s := agents(&machine{files: map[string]*program{npm: file}}, npm)
	var failed *domain.CodexFailure
	got, err := s.Stopping(context.Background(), codex.Expected{})
	if got.Path != "" || !errors.As(err, &failed) || failed.Code != lacks.Code {
		t.Fatal(got, err)
	}
	if code := resolved(t, s, codex.Expected{}); code != lacks.Code {
		t.Fatal(code)
	}
}
