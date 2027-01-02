package result

import (
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestDurableResultChangedRecordAndSuppliedPublicationRefuse(t *testing.T) {
	mutations := map[string]func(*repoport.RetainRequest){
		"owner":        func(q *repoport.RetainRequest) { q.Binding.OwnerID = "other" },
		"session":      func(q *repoport.RetainRequest) { q.Binding.SessionID = "other" },
		"task":         func(q *repoport.RetainRequest) { q.Binding.TaskID = "other" },
		"epoch":        func(q *repoport.RetainRequest) { q.Binding.TaskEpoch++ },
		"participant":  func(q *repoport.RetainRequest) { q.Binding.ParticipantID = "other" },
		"turn":         func(q *repoport.RetainRequest) { q.Binding.TurnID = "other" },
		"generation":   func(q *repoport.RetainRequest) { q.Binding.TurnGeneration++ },
		"result":       func(q *repoport.RetainRequest) { q.Result.ID = "other" },
		"code":         func(q *repoport.RetainRequest) { q.Result.Code = "OTHER" },
		"payload":      func(q *repoport.RetainRequest) { q.Payload = []byte("other") },
		"conversation": func(q *repoport.RetainRequest) { q.Conversation.ProviderReplyID = "other" },
		"evidence":     func(q *repoport.RetainRequest) { q.Conversation.Evidence.EvidenceID = "other" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			n, s, _ := durableFixture(t, TextLimits())
			q := conversationResultFixture()
			r, err := n.Retain(context.Background(), q)
			if err != nil {
				t.Fatal(err)
			}
			changed := q
			mutate(&changed)
			if _, err := n.Retain(context.Background(), changed); !errors.Is(err, Conflict) {
				t.Fatal("changed record accepted", err)
			}
			read := resultReadFixture(r)
			read.Binding = changed.Binding
			read.Result = changed.Result
			if read.Binding != q.Binding || read.Result != q.Result {
				if _, err := n.Read(context.Background(), read); !errors.Is(err, Mismatch) {
					t.Fatal("inexact read accepted", err)
				}
			}
			if s.appendCalls != 1 || s.poisonCalls != 0 {
				t.Fatal("conflict mutated storage")
			}
		})
	}
	n, _, _ := durableFixture(t, TextLimits())
	r, err := n.Retain(context.Background(), requestFixture())
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*repoport.ResultRead){
		func(q *repoport.ResultRead) { q.Publication.Digest[0] ^= 1 },
		func(q *repoport.ResultRead) { q.Publication.EncodedBytes++ },
		func(q *repoport.ResultRead) { q.Publication.Root.Inode++ },
		func(q *repoport.ResultRead) { q.Publication.StorageRoot.Inode++ },
		func(q *repoport.ResultRead) { q.Binding.ProfileID = "other" },
	} {
		q := resultReadFixture(r)
		mutate(&q)
		if _, err := n.Read(context.Background(), q); !errors.Is(err, Mismatch) {
			t.Fatal("publication mismatch accepted", err)
		}
	}
}

func TestDurableResultCapacityCountsOldRecordsAndEmptyPayloads(t *testing.T) {
	n, s, _ := durableFixture(t, Limits{
		Results:     2,
		ResultBytes: 4,
		TotalBytes:  5,
	})
	q := requestFixture()
	q.Payload = []byte{0, 255, 1, 2}
	r, err := n.Retain(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	nextScope := scopeFixture()
	nextScope.BackendGeneration = "next"
	next := reopenFixture(t, n, s, nextScope)
	newQ := q
	newQ.Binding.BackendGeneration = "next"
	newQ.Payload = []byte{1, 2}
	if _, err := next.Retain(context.Background(), newQ); !errors.Is(err, Capacity) {
		t.Fatal("old payload did not count", err)
	}
	newQ.Payload = nil
	if _, err := next.Retain(context.Background(), newQ); err != nil {
		t.Fatal(err)
	}
	newQ.Binding.OperationID = "third"
	if _, err := next.Retain(context.Background(), newQ); !errors.Is(err, Capacity) {
		t.Fatal("empty payload evaded record count", err)
	}
	if _, err := next.Read(context.Background(), resultReadFixture(r)); err != nil {
		t.Fatal("capacity evicted old bytes", err)
	}
	if len(s.files) != 2 || s.poisonCalls != 0 {
		t.Fatal("capacity changed/fenced storage")
	}
}

func TestDurableResultInvalidCompositionAndRequestsHaveNoStorageEffects(t *testing.T) {
	root := Root{
		Path:      "/fixture/chat",
		ProfileID: "profile",
		Identity: journal.Root{
			Device:   1,
			Inode:    2,
			OwnerUID: 3,
		},
	}
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	var typedNil *nilContextFixture
	if validResultComposition(typedNil, ctx, root, scopeFixture(), TextLimits(), "create") || validResultComposition(ctx, typedNil, root, scopeFixture(), TextLimits(), "create") {
		t.Fatal("typed nil context accepted")
	}
	for _, mode := range []string{"", "OPEN", "repair"} {
		if validResultComposition(ctx, ctx, root, scopeFixture(), TextLimits(), mode) {
			t.Fatal("invalid mode accepted")
		}
	}
	for _, limits := range []Limits{{}, {
		Results:     MaxResults + 1,
		ResultBytes: 8192,
		TotalBytes:  8192,
	}, {
		Results:     1,
		ResultBytes: 8193,
		TotalBytes:  8193,
	}, {
		Results:     1,
		ResultBytes: 4,
		TotalBytes:  3,
	}, {
		Results:     1,
		ResultBytes: 8192,
		TotalBytes:  MaxTotalBytes + 1,
	}} {
		if validResultComposition(ctx, ctx, root, scopeFixture(), limits, "create") {
			t.Fatal("invalid limits accepted")
		}
	}
	if validResultComposition(cancelled, ctx, root, scopeFixture(), TextLimits(), "create") {
		t.Fatal("cancelled create accepted")
	}
	n, s, _ := durableFixture(t, TextLimits())
	for _, mutate := range []func(*repoport.RetainRequest){
		func(q *repoport.RetainRequest) { q.Binding.TaskEpoch = 0 }, func(q *repoport.RetainRequest) { q.Result.Code = "raw private error" }, func(q *repoport.RetainRequest) { q.Payload = make([]byte, 8193) }, func(q *repoport.RetainRequest) {
			q.Conversation = conversationResultFixture().Conversation
			q.Conversation.Complete = false
		},
	} {
		q := requestFixture()
		mutate(&q)
		if r, err := n.Retain(ctx, q); r != nil || !errors.Is(err, Invalid) {
			t.Fatal("invalid request accepted", err)
		}
	}
	q := requestFixture()
	q.Binding.BackendGeneration = "other"
	if _, err := n.Retain(ctx, q); !errors.Is(err, Mismatch) {
		t.Fatal("foreign scope accepted", err)
	}
	if _, err := n.Retain(cancelled, requestFixture()); !errors.Is(err, Unavailable) {
		t.Fatal("cancelled retention accepted", err)
	}
	if _, err := n.Retain(typedNil, requestFixture()); !errors.Is(err, Invalid) {
		t.Fatal("nil retention context accepted", err)
	}
	if s.appendCalls != 0 || s.poisonCalls != 0 {
		t.Fatal("validation mutated storage")
	}
	if _, err := new(Repo).Read(ctx, repoport.ResultRead{}); !errors.Is(err, Unavailable) {
		t.Fatal("zero native owner accepted", err)
	}
	var absent *Repo
	if err := absent.Close(); !errors.Is(err, Invalid) {
		t.Fatal("nil Close accepted", err)
	}
}
