package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAuthorityRevocationBeforeEffectAndBeforeDisclosure(t *testing.T) {
	for _, denyAt := range []int{1, 2, 3} {
		t.Run(string(rune('0'+denyAt)), func(t *testing.T) {
			s, _, a, f := setup(task.Codex)
			a.denyAt = denyAt
			_, _ = s.Create(ctx, request(task.Codex))
			if f.calls != 0 {
				t.Fatal("effect after authority loss")
			}
		})
	}
	s, _, a, f := setup(task.Codex)
	create(t, s, task.Codex)
	a.denied = true
	_, err := s.Create(ctx, request(task.Codex))
	if err == nil || f.reads != 0 || f.calls != 1 {
		t.Fatal("disclosed revoked task")
	}
}

func TestDisclosureRechecksAfterEffect(t *testing.T) {
	s, j, a, f := setup(task.Codex)
	a.denyAt = 4
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r == nil || r.Receipt != (task.Receipt{State: task.Uncertain}) || f.calls != 1 {
		t.Fatal(r, err, f.calls)
	}
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Receipt.State != task.Known {
		t.Fatal("lost durable receipt after disclosure refusal")
	}
}

// Nothing happened on a provider refusal, so a caller that lost authority
// afterwards is still refused rather than told the outcome is unknown.
func TestProviderRefusalStaysRefusedAfterLateWithdrawal(t *testing.T) {
	for _, withdrawn := range []string{"parent", "binding"} {
		t.Run(withdrawn, func(t *testing.T) {
			f := parentWindowSetup(t, task.Codex, task.Create)
			f.provider.receipt = task.Receipt{State: task.Rejected, Code: "CONTROLLED_REFUSAL"}
			f.journal.afterFinish = func() {
				if withdrawn == "parent" {
					f.authority.withdrawn = true
				} else {
					f.authority.denied = true
				}
			}
			if out, err := f.mutate(); !errors.Is(err, task.ErrState) || out != nil {
				t.Fatal("refusal became another outcome", out, err)
			}
			requireAbsent(t, f.route, true)
		})
	}
}

func TestUntrustedParentCannotReceiveTaskResult(t *testing.T) {
	s, _, a, f := setup(task.Codex)
	req := request(task.Codex)
	req.Parent.ThreadID = "unrelated-root"
	_, err := s.Create(ctx, req)
	if err == nil || f.calls != 0 {
		t.Fatal(err, f.calls)
	}
	create(t, s, task.Codex)
	complete(t, s)
	a.parentDenied = true
	if _, err = s.Create(ctx, request(task.Codex)); err == nil || f.calls != 1 {
		t.Fatal(err, f.calls)
	}
}
