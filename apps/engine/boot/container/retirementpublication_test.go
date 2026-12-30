package container

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// freshSessionMethods are the methods of the session alone, without the guard.
func freshSessionMethods(t *testing.T, r *container) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(bind.Session(r.fresh != nil, r.chat().session))
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// lostHandoffStore publishes and then loses the reply.
type lostHandoffStore struct {
	*nativeReadHandoffStore
	fences int
}

func (s *lostHandoffStore) Publish(ctx context.Context, expected [32]byte, record handoff.Record) (*handoff.Head, error) {
	if _, err := s.nativeReadHandoffStore.Publish(ctx, expected, record); err != nil {
		return nil, err
	}
	return nil, errors.New("publication reply lost")
}

func (s *lostHandoffStore) Fence(context.Context) error {
	s.fences++
	return nil
}

// refusingRetirementJournal loses the retirement publication of the journal.
type refusingRetirementJournal struct{ *nativeReadRetirementJournal }

func (j refusingRetirementJournal) Retire(context.Context, domainjournal.RetirementWrite) (*domainjournal.RetirementReceipt, error) {
	j.retireCalls++
	return nil, errors.New("retirement reply lost")
}

// A publication whose reply is lost is unknown, fenced and never published
// again: the one prepare stays claimed and nothing can be acknowledged.
func TestRetirementLostPublicationStaysUnknownAndIsNeverRetried(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	journal, store := nativeReadEmptyRetirement(t, f)
	lost := &lostHandoffStore{nativeReadHandoffStore: store}
	service, err := chathandoff.New(lost)
	if err != nil {
		t.Fatal(err)
	}
	f.run.chat().retirement = (&chatArea{freeze: f.run.freezeForRetirement, release: f.run.closeCodexRead, handoffs: service, binding: nativeReadBinding(f)}).retirement()
	out := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "lost-handoff"})
	if out.Status != "unknown" || out.Code != "CHAT_HANDOFF_UNKNOWN" || out.Data != nil {
		t.Fatal("lost publication", out)
	}
	if journal.retireCalls != 1 || store.publishes != 1 || lost.fences != 1 {
		t.Fatal("lost publication was kept or repeated", journal.retireCalls, store.publishes, lost.fences)
	}
	out = retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "second-handoff"})
	if out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("second prepare", out)
	}
	digest := fmt.Sprintf("%x", store.head.Record.Publication.ReceiptDigest)
	out = retirementCall(t, f.run, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "lost-handoff", ReceiptDigest: digest})
	if out.Status != "refused" || out.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("unpublished ACK", out)
	}
	if journal.retireCalls != 1 || store.publishes != 1 {
		t.Fatal("unknown publication was retried", journal.retireCalls, store.publishes)
	}
}

// An unknown close of the original reader ends the sequence before the next
// owner is touched, although every later step would succeed.
func TestRetirementUnknownReaderCloseFreezesNothingElse(t *testing.T) {
	f := newNativeCodexReadFixture(t)
	f.profiles.open = func() (*TaskProfile, error) {
		f.opens.Add(1)
		return f.source.publication.f.profile, task.ErrUnknown
	}
	out, err := f.run.ReadSelectedCodex(context.Background(), thread.Request{})
	nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
	journal, store := nativeReadEmptyRetirement(t, f)
	prepared := retirementCall(t, f.run, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "unknown-reader"})
	if prepared.Status != "unknown" || prepared.Code != "NATIVE_RETIREMENT_UNKNOWN" {
		t.Fatal("unknown reader close", prepared)
	}
	if f.run.computer().ingress.rootState().Retiring() || f.run.chat().browser.State().Quiesced || journal.retireCalls != 0 || store.publishes != 0 {
		t.Fatal("a later owner was frozen after an unknown close", journal.retireCalls, store.publishes)
	}
}
