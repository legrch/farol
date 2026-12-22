package checkpoint_test

import (
	"context"
	"errors"
	"testing"

	storeport "github.com/legrch/farol/modules/chat/app/ports/store"
	cp "github.com/legrch/farol/modules/chat/app/services/checkpoint"
	cb "github.com/legrch/farol/modules/chat/domain/budget"
	domaincheckpoint "github.com/legrch/farol/modules/chat/domain/checkpoint"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	"github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/chat/infra/result"
)

type originals struct {
	snapshot  cp.OriginalSnapshot
	active    bool
	checks    int
	checkHook func(int)
	readHook  func()
}

func (o *originals) Original(_ context.Context, b cb.Binding) (cp.OriginalSnapshot, error) {
	if o.readHook != nil {
		o.readHook()
	}
	if !o.active || b != o.snapshot.Source.Binding {
		return cp.OriginalSnapshot{}, errors.New("unavailable")
	}
	return o.snapshot, nil
}

func (o *originals) CheckOriginal(ctx context.Context, b cb.Binding, r uint64) error {
	o.checks++
	if o.checkHook != nil {
		o.checkHook(o.checks)
	}
	if ctx.Err() != nil || !o.active || b != o.snapshot.Source.Binding || r != o.snapshot.Source.Revision {
		return errors.New("stale")
	}
	return nil
}

type retained struct {
	values  map[string]storeport.RetainRequest
	reads   int
	missing bool
	hook    func()
	memory  *result.Memory
}

func (r *retained) Retain(ctx context.Context, q storeport.RetainRequest) (*storeport.RetainReceipt, error) {
	return r.memory.Retain(ctx, q)
}

func (r *retained) Fence(context.Context) error { return nil }

func (r *retained) Read(_ context.Context, q storeport.ResultRead) (*storeport.RetainRequest, error) {
	r.reads++
	if r.hook != nil {
		r.hook()
	}
	if r.missing {
		return nil, errors.New("original result missing")
	}
	v, ok := r.values[q.Result.ID]
	if !ok {
		return nil, errors.New("missing")
	}
	v.Payload = append([]byte(nil), v.Payload...)
	return &v, nil
}

func retainedMetadata() conversation.Retained {
	s := selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "high"}
	f := selection.Facts{Model: selection.ControlFact{Value: "model", Literal: "Model", Source: selection.FactPublicControl}, ObservedAtMillis: 1}.Projection()
	return conversation.Retained{ProviderConversationID: "conversation", ProviderUserTurnID: "user", ProviderReplyID: "reply", Requested: s, Observed: f, Complete: true, Evidence: selection.Evidence{Requested: s, Admitted: s, Observed: f, ResolutionSource: "unknown", AdmissionSource: "chat-policy", ObservationSource: "field-facts", PinnedSource: "configured-pinned-scope", EvidenceID: "evidence"}}
}

func TestSourceAppendRevocationAndMissingOriginalFailClosed(t *testing.T) {
	t.Run("missing-result", func(t *testing.T) {
		f := compose(t, 3)
		f.results.missing = true
		if _, err := prepareOn(f.service, context.Background(), binding(), "c", "o", policy()); err == nil {
			t.Fatal("missing original accepted")
		}
	})
	t.Run("revoked-after-read", func(t *testing.T) {
		f := compose(t, 3)
		f.results.hook = func() { f.original.active = false }
		if _, err := prepareOn(f.service, context.Background(), binding(), "c", "o", policy()); err == nil {
			t.Fatal("late result disclosed")
		}
	})
	t.Run("append-before-publish", func(t *testing.T) {
		f := compose(t, 3)
		p := prepare(t, f)
		f.original.snapshot.Source.Revision++
		if _, err := publishOn(f.service, context.Background(), p); err != cb.Stale || f.store.writes != 0 {
			t.Fatal("stale checkpoint published", err)
		}
	})
	t.Run("append-after-write", func(t *testing.T) {
		f := compose(t, 3)
		p := prepare(t, f)
		f.store.hook = func() { f.original.snapshot.Source.Revision++ }
		if _, err := publishOn(f.service, context.Background(), p); err != domaincheckpoint.PublicationUnknown {
			t.Fatal("uncertain stale write became known", err)
		}
	})
	t.Run("old-account", func(t *testing.T) {
		f := compose(t, 3)
		p := prepare(t, f)
		f.original.active = false
		if _, err := windowOf(f.service, context.Background(), p); err != cb.Stale {
			t.Fatal("revoked source disclosed", err)
		}
		b := binding()
		b.AccountID = "new-account"
		if _, err := materialized(f.service, context.Background(), p, b); err != cb.Stale {
			t.Fatal("old account request materialized", err)
		}
	})
	t.Run("stale-recovery", func(t *testing.T) {
		f := compose(t, 3)
		p := prepare(t, f)
		_, _ = publishOn(f.service, context.Background(), p)
		f.original.snapshot.Source.Revision++
		if _, err := recoverOn(f.service, context.Background(), binding(), "checkpoint", "checkpoint-operation", policy()); err != cb.Stale {
			t.Fatal("stale checkpoint recovered", err)
		}
	})
}

func TestIncompleteHistoryReturnsExactUnansweredIdentity(t *testing.T) {
	f := compose(t, 1)
	events := f.original.snapshot.Source.Events
	f.original.snapshot.Source.Events = append(events[:3], events[4:]...)
	_, err := prepareOn(f.service, context.Background(), binding(), "c", "o", policy())
	var failure *cb.Failure
	if !errors.As(err, &failure) || !errors.Is(err, cb.Incomplete) || len(failure.Unresolved) != 1 || failure.Unresolved[0].CallEventID != "event-0-1" || failure.Unresolved[0].ToolOperationID != "tool-0" || failure.Unresolved[0].Outcome != cb.Pending {
		t.Fatal("lost incomplete operation identity", err)
	}
}
