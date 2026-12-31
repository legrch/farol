package task

// Controlled policy fixtures use the existing Task Owner and atomic memory
// journal. They qualify neither native persistence nor actual parent delivery.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
)

// The first delivery has completed its pre-admission checks before a second
// caller publishes the identical operation. The existing Owner then returns
// that operation without granting another effect or rewriting its receipt.
type deliveryAdmissionBarrier struct {
	repo.SelectedJournal
	entered, release chan struct{}
}

// Deliver delivers without an exact target, which only tests ask for.
func (s *Service) Deliver(ctx context.Context, req DeliverCommand) (*DeliverResult, error) {
	return s.deliver(ctx, req, "", nil)
}

func (j *deliveryAdmissionBarrier) Admit(ctx context.Context, i task.Intent, revision uint64, next task.Task) (*repo.Admission, error) {
	close(j.entered)
	<-j.release
	return j.SelectedJournal.Admit(ctx, i, revision, next)
}

func TestDeliveryAdmissionRaceRechecksAuthorityBeforeReceiptDisclosure(t *testing.T) {
	for _, state := range []task.ReceiptState{task.Known, task.Rejected, task.Uncertain} {
		for _, window := range []string{"unchanged", "parent-withdrawn", "parent-rebound", "binding-withdrawn", "caller-cancelled"} {
			t.Run(string(state)+"/"+window, func(t *testing.T) {
				_, j, baseAuthority, provider, delivery := setup(task.Codex)
				a := &parentWindowAuthority{fakeAuthority: baseAuthority, parent: request(task.Codex).Parent}
				_, route := ownerRoute(t, j)
				service, err := NewOwned(route, a, map[task.Provider]client.Provider{task.Codex: provider}, delivery, intent.Fingerprint, providerclient.NewProgress)
				if err != nil {
					t.Fatal(err)
				}
				create(t, service, task.Codex)
				complete(t, service)
				if state == task.Rejected {
					delivery.receipt = task.Receipt{State: task.Rejected, Code: "PARENT_REFUSED"}
				} else if state == task.Uncertain {
					delivery.err = errors.New("controlled lost parent acknowledgement")
				}
				barrier := &deliveryAdmissionBarrier{SelectedJournal: route, entered: make(chan struct{}), release: make(chan struct{})}
				stale, err := NewOwned(barrier, a, map[task.Provider]client.Provider{task.Codex: provider}, delivery, intent.Fingerprint, providerclient.NewProgress)
				if err != nil {
					t.Fatal(err)
				}
				call, cancel := context.WithCancel(ctx)
				defer cancel()
				type outcome struct {
					response *DeliverResult
					err      error
				}
				done := make(chan outcome, 1)
				go func() {
					out, err := stale.Deliver(call, DeliverCommand{"delivery", "task-1"})
					done <- outcome{out, err}
				}()
				await(t, barrier.entered)
				winner, err := service.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
				if err != nil || winner == nil || winner.Receipt.State != state {
					close(barrier.release)
					t.Fatalf("competing delivery: out=%+v err=%v", winner, err)
				}
				wantErr := task.ErrState
				switch window {
				case "parent-withdrawn":
					a.withdrawn = true
				case "parent-rebound":
					a.parent = task.Parent{ThreadID: "replacement-parent", TurnID: "replacement-turn"}
				case "binding-withdrawn":
					a.mu.Lock()
					a.denied = true
					a.mu.Unlock()
				case "caller-cancelled":
					cancel()
					wantErr = context.Canceled
				}
				close(barrier.release)
				out := <-done
				if window == "unchanged" {
					if out.err != nil || out.response == nil || out.response.Receipt.State != state {
						t.Fatalf("exact operation race: out=%+v err=%v", out.response, out.err)
					}
				} else if state != task.Rejected {
					// The effect happened or may have: unknown, with no receipt.
					if out.err != nil || out.response == nil || out.response.Receipt != (task.Receipt{State: task.Uncertain}) {
						t.Errorf("withdrawn caller was not told unknown: out=%+v err=%v", out.response, out.err)
					}
				} else if !errors.Is(out.err, wantErr) || out.response != nil {
					t.Errorf("withdrawn caller received competing delivery receipt: out=%+v err=%v", out.response, out.err)
				}
				retained, err := j.Lookup(ctx, "delivery")
				if err != nil || retained == nil || retained.Receipt.State != state || retained.Settled != (state != task.Uncertain) || delivery.calls != 1 || provider.calls != 1 {
					t.Fatalf("race changed durable evidence or repeated effect: op=%+v err=%v delivery=%d provider=%d", retained, err, delivery.calls, provider.calls)
				}
				snapshot, err := j.Read(ctx, "task-1")
				if err != nil || snapshot == nil || snapshot.Task.Parent != request(task.Codex).Parent || snapshot.Task.Result != "final" || (snapshot.Pending == "delivery") != (state == task.Uncertain) {
					t.Fatalf("race changed parent/result or cleared unknown: snapshot=%+v err=%v", snapshot, err)
				}
			})
		}
	}
}

// The parent already holds the result, so a binding lost after the receipt was
// stored withholds it without claiming the delivery was refused.
func TestBindingWithdrawalAfterDeliveryWithholdsTheReceiptAsUnknown(t *testing.T) {
	_, base, a, p, d := setup(task.Codex)
	j := &parentWindowJournal{fakeJournal: base}
	s := newService(j, a, map[task.Provider]client.Provider{task.Codex: p}, d)
	create(t, s, task.Codex)
	complete(t, s)
	j.afterFinish = func() { a.denied = true }
	out, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err != nil || out == nil || out.Receipt != (task.Receipt{State: task.Uncertain}) || d.calls != 1 {
		t.Fatal(out, err, d.calls)
	}
	if op, err := j.Lookup(ctx, "delivery"); err != nil || !op.Settled || op.Receipt.State != task.Known {
		t.Fatal("lost the delivery receipt", op, err)
	}
}

func TestDeliverRefusesMalformedCommandsBeforeAnyEffect(t *testing.T) {
	s, j, _, _, d := setup(task.Codex)
	if out, err := s.Deliver(ctx, DeliverCommand{OperationID: "", TaskID: "task-1"}); out != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("deliver without operation id: %+v %v", out, err)
	}
	if out, err := s.DeliverExact(ctx, DeliverExactCommand{OperationID: "deliver-1", TaskID: "task-1"}); out != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("exact deliver without target: %+v %v", out, err)
	}
	if d.calls != 0 || len(j.ops) != 0 {
		t.Fatalf("refused delivery had effects: sends=%d ops=%d", d.calls, len(j.ops))
	}
}

// A delivery's identity covers the retained result it sends, so a replay cannot
// pass for a delivery of other text.
func TestDeliveryIdentityCoversTheDeliveredResult(t *testing.T) {
	s, j, _, _, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	if _, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"}); err != nil {
		t.Fatal(err)
	}
	op, err := j.Lookup(ctx, "delivery")
	if err != nil || op == nil {
		t.Fatal(err)
	}
	identified := op.Intent
	identified.Digest = ""
	canonical, err := json.Marshal(struct {
		Intent  task.Intent
		Message string
	}{identified, "final"})
	digest := sha256.Sum256(canonical)
	if err != nil || op.Intent.Digest != hex.EncodeToString(digest[:]) {
		t.Fatal("delivery identity changed", err)
	}
}

// parentWaitAuthority lets a test change the world while the parent is asked.
type parentWaitAuthority struct {
	*parentWindowAuthority
	during func()
}

func (a *parentWaitAuthority) RecheckParent(ctx context.Context, parent task.Parent) error {
	if a.during != nil {
		a.during()
	}
	return a.parentWindowAuthority.RecheckParent(ctx, parent)
}

type breakableJournal struct {
	*parentWindowJournal
	broken bool
}

func (j *breakableJournal) Fenced() bool { return j.broken }

// The last parent check before the delivery may wait. Nothing is sent after it
// for a journal that can no longer keep the outcome, nor for a caller that left.
func TestNoDeliveryAfterAParentWaitThatOutlivedIt(t *testing.T) {
	for _, window := range []string{"journal-broken", "caller-cancelled"} {
		t.Run(window, func(t *testing.T) {
			_, base, baseAuthority, provider, delivery := setup(task.Codex)
			j := &breakableJournal{parentWindowJournal: &parentWindowJournal{fakeJournal: base}}
			a := &parentWaitAuthority{parentWindowAuthority: &parentWindowAuthority{fakeAuthority: baseAuthority, parent: request(task.Codex).Parent}}
			_, route := ownerRoute(t, j)
			s, err := NewOwned(route, a, map[task.Provider]client.Provider{task.Codex: provider}, delivery, intent.Fingerprint, providerclient.NewProgress)
			if err != nil {
				t.Fatal(err)
			}
			create(t, s, task.Codex)
			complete(t, s)
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			fault := cancel
			if window == "journal-broken" {
				fault = func() { j.broken = true }
			}
			// Only the check between the durable intention and the send follows Admit.
			j.afterAdmit = func() { a.during = fault }
			out, err := s.Deliver(call, DeliverCommand{"delivery", "task-1"})
			if delivery.calls != 0 {
				t.Fatal("the parent was sent the result", delivery.calls)
			}
			if err != nil || out == nil || out.Receipt != (task.Receipt{State: task.Uncertain}) {
				t.Fatalf("out=%+v err=%v", out, err)
			}
			if op, err := j.Lookup(ctx, "delivery"); err != nil || op == nil || op.Settled {
				t.Fatal("the unsent intention was settled", op, err)
			}
		})
	}
}

func TestDeliveryIsSeparateFromCompletionAndLostAckCannotResend(t *testing.T) {
	s, j, a, f, d := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	if d.calls != 0 {
		t.Fatal("completion delivered implicitly")
	}
	d.err = errors.New("lost parent acknowledgement")
	r, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	reconnect := newService(j, a, map[task.Provider]client.Provider{task.Codex: f}, d)
	r, err = reconnect.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err != nil || r.Receipt.State != task.Uncertain || d.calls != 1 {
		t.Fatal(r, err, d.calls)
	}
	_, err = reconnect.Deliver(ctx, DeliverCommand{"other-delivery", "task-1"})
	if !errors.Is(err, task.ErrUnknown) || d.calls != 1 || d.parent != (task.Parent{ThreadID: "parent", TurnID: "parent-turn"}) {
		t.Fatal(err, d)
	}
}

func TestDeliveryAcknowledgementReplaysWithoutSending(t *testing.T) {
	s, _, _, _, d := setup(task.Claude)
	create(t, s, task.Claude)
	complete(t, s)
	for n := 0; n < 2; n++ {
		r, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
		if err != nil || r.Receipt.State != task.Known {
			t.Fatal(r, err)
		}
	}
	if d.calls != 1 {
		t.Fatal(d.calls)
	}
}

func TestDeliveredResultCannotBeSentWithAnotherKey(t *testing.T) {
	s, _, _, _, d := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	_, err := s.Deliver(ctx, DeliverCommand{"delivery", "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Deliver(ctx, DeliverCommand{"different-delivery", "task-1"})
	if !errors.Is(err, task.ErrState) || d.calls != 1 {
		t.Fatal(err, d.calls)
	}
}
