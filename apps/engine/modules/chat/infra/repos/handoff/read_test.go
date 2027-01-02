package handoff

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestRepositoryRefusesCrossRootsAndBadChain(t *testing.T) {
	for _, name := range []string{"profile", "parent", "chat", "ACK-first", "missing-ACK", "malformed"} {
		t.Run(name, func(t *testing.T) {
			r := recordFixture()
			switch name {
			case "profile":
				r.Publication.Binding.ProfileID = "other"
				r.Receipt.Write.Scope.ProfileID = "other"
			case "parent":
				r.Publication.Binding.ParentRoot.Inode++
			case "chat":
				r.Publication.Binding.ChatRoot.Inode++
				r.Receipt.Write.Root.Inode++
			case "ACK-first":
				r = nextRecord(t, r)
			case "missing-ACK":
				r = nextRecord(t, nextRecord(t, r))
				r.ACK = nil
			}
			raw, err := encode(r)
			if name == "malformed" {
				raw = []byte("{")
			} else if err != nil {
				raw = []byte("null")
			}
			d := &memoryDisk{records: [][]byte{raw}}
			if h, err := repoFixture(d).LoadHandoff(context.Background()); !errors.Is(err, Unknown) || h != nil {
				t.Fatal("bad persisted record accepted", err)
			}
		})
	}
}

func TestRepositoryRejectsHistoricalGenerationAndAttemptReuse(t *testing.T) {
	r := recordFixture()
	history := []handoff.Record{}
	for i := 0; i < 4; i++ {
		history = append(history, r)
		if i < 3 {
			r = nextRecord(t, r)
		}
	}
	n := recordFixture()
	n.Publication.Binding = r.Consumption.NextBinding
	n.Receipt.Write.Scope = r.Consumption.Next
	n.Publication.HandoffID = "handoff-2"
	if reused(history, n) {
		t.Fatal("fresh actual generation refused")
	}
	bad := handoff.CopyRecord(n)
	bad.Publication.HandoffID = "handoff-1"
	if !reused(history, bad) {
		t.Fatal("old handoff ID reused")
	}
	consumed := nextRecord(t, nextRecord(t, nextRecord(t, n)))
	consumed.Consumption.Next.BackendGeneration = "generation-1"
	consumed.Consumption.NextBinding.BackendGeneration = "generation-1"
	if !reused(history, consumed) {
		t.Fatal("old origin generation reused")
	}
}

func TestRepositoryCrossBuildRefusesNonemptyAncestorBeforeAppendAndOnRead(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled-%t", cancelled), func(t *testing.T) {
			ctx := context.Background()
			d := &memoryDisk{}
			original := historyRecord(recordFixture().Publication.Binding, "handoff-1", historyTurnSpec{"operation", "owner", cancelled})
			anchor := historyCycle(t, d, original, historyNextBinding(original.Publication.Binding, 2))
			repository := repoFixture(d)
			head := publishRetirementHead(t, repository, historyRecord(anchor.Consumption.NextBinding, "handoff-2"))
			if head.EmptyRetirementChain || len(head.Record.Receipt.Write.Turns) != 0 {
				t.Fatal("latest empty retirement hid ancestor")
			}
			next := nextBuildRecord(t, *head.Record, 3, "new-build")
			calls, count, digest := d.calls, len(d.records), head.Digest
			service, _ := handoffcap.New(repository)
			if got, err := consumeOnce(service, ctx, *next.Consumption); got != nil || !errors.Is(err, domain.ErrHandoffRefused) || d.calls != calls || d.fenced {
				t.Fatal("nonempty ancestor reached consume publication", err)
			}
			// Direct append has to enforce the same rule without the service.
			if got, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
				PriorDigest: digest,
				Record:      next,
			}); got != nil || !errors.Is(err, Refused) || d.calls != calls || len(d.records) != count || d.fenced {
				t.Fatal("direct append bypassed ancestor refusal", err)
			}
			if got, err := repository.LoadHandoff(ctx); err != nil || got.Digest != digest || got.EmptyRetirementChain {
				t.Fatal("known refusal changed retained head", err)
			}
			// A canonical individually valid record is not a valid retained chain.
			raw, err := encode(next)
			if err != nil {
				t.Fatal("record alone should be structurally valid", err)
			}
			d.records = append(d.records, raw)
			if got, err := repoFixture(d).LoadHandoff(ctx); got != nil || !errors.Is(err, Unknown) || !d.fenced || d.calls != calls {
				t.Fatal("read accepted an incompatible persisted edge", err)
			}
		})
	}
}

func TestAdjacencyRequiresCaptureFirst(t *testing.T) {
	store := repoFixture(&memoryDisk{})

	first := recordFixture()
	ack := nextRecord(t, first)
	if !store.owner.follows(&handoff.Head{}, nil, first) || store.owner.follows(&handoff.Head{}, nil, ack) {
		t.Fatal("only capture can start the chain")
	}
}
