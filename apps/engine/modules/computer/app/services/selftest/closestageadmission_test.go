package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestReserveRefusesWhatIsNotTheOriginalAttempt(t *testing.T) {
	type reservation struct{ operation, workspace string }
	for name, edit := range map[string]func(*harness) reservation{
		"no operation":  func(*harness) reservation { return reservation{} },
		"bad workspace": func(*harness) reservation { return reservation{original, "a/b"} },
		"no record":     func(*harness) reservation { return reservation{operation: original} },
		"foreign":       func(*harness) reservation { return reservation{original, "other"} },
		"settled": func(h *harness) reservation {
			h.l.records[original].pending = false
			return reservation{operation: original}
		},
		"with a process": func(h *harness) reservation {
			h.l.records[original].process = &ledger.Process{}
			return reservation{operation: original}
		},
		"wrong path": func(h *harness) reservation {
			h.l.records[original].attempt.path = "wrong"
			return reservation{operation: original}
		},
		"unsettled prior": func(h *harness) reservation {
			h.l.records[other] = &recordDouble{pending: true}
			return reservation{operation: original}
		},
		"admission closed": func(h *harness) reservation {
			_, _ = h.v.CloseStageAdmission(context.Background(), CloseStageAdmissionCommand{})
			return reservation{operation: original}
		},
		"stage held": func(h *harness) reservation {
			h.v.s.stagePending = true
			return reservation{operation: original}
		},
		"lifetime ended": func(h *harness) reservation {
			ended, cancel := context.WithCancel(context.Background())
			cancel()
			h.configure(true, h.owner, ended)
			return reservation{operation: original}
		},
	} {
		h := newHarness(t, context.Background())
		if name != "no record" {
			h.admit(t, nil, original)
		}
		cmd := edit(h)
		pending := h.v.s.stagePending
		if lease, err := Reserve(context.Background(), h.v, cmd.operation, cmd.workspace); lease != nil || !errors.Is(err, ErrUnavailable) || h.v.s.stagePending != pending {
			t.Fatal("stage admitted", name)
		}
		if r := h.l.records[original]; r != nil && r.attempt != nil && r.attempt.st.attempted {
			t.Fatal("refused stage consumed the original attempt", name)
		}
	}
}
