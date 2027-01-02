package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestRepositoryComparePublishAndReplay(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repository := repoFixture(d)
	r := recordFixture()
	head, err := repository.LoadHandoff(ctx)
	if err != nil || head.Record != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		prior := head.Digest
		head, err = advance(ctx, repository, prior, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = repository.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: prior,
			Record:      r,
		}); !errors.Is(err, Refused) {
			t.Fatal("replayed transition", err)
		}
		if i < 3 {
			r = nextRecord(t, r)
		}
	}
	if d.calls != 4 {
		t.Fatal("refused replay wrote bytes")
	}
	reopened := repoFixture(d)
	loaded, err := reopened.LoadHandoff(ctx)
	if err != nil || loaded.Digest != head.Digest || loaded.Record.Stage != handoff.Consumed {
		t.Fatal("consumed fence lost", err)
	}
}

// Memory storage qualifies the persisted codec/chain, not native files or exit.
func TestRepositoryNeverDispatchedRoundtripAndReplay(t *testing.T) {
	for _, count := range []int{1, 8} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := cancelledRecordFixture()
			seed := r.Receipt.Write.Turns[0]
			r.Receipt.Write.Turns = nil
			for index := 0; index < count; index++ {
				v := seed
				v.Binding.OperationID = fmt.Sprintf("operation-%04d", index)
				v.Binding.TurnID = fmt.Sprintf("turn-%04d", index)
				v.Snapshot.Identity.OperationID = v.Binding.OperationID
				v.Snapshot.Identity.TurnID = v.Binding.TurnID
				v.AcknowledgedRevision = uint64(3 * (index + 1))
				r.Receipt.Write.Turns = append(r.Receipt.Write.Turns, v)
			}
			r.Receipt.Write.PreviousRevision = uint64(3 * count)
			r.Receipt.Write.Revision = r.Receipt.Write.PreviousRevision + 1
			repositoryRoundtrip(t, r, false)
		})
	}
}

func TestRepositoryPublicationFailureFencesReopen(t *testing.T) {
	for _, fault := range []string{"partial", "lost"} {
		t.Run(fault, func(t *testing.T) {
			d := &memoryDisk{fault: fault}
			repository := repoFixture(d)
			if h, err := repository.PublishHandoff(context.Background(), repoport.HandoffParams{
				PriorDigest: [32]byte{},
				Record:      recordFixture(),
			}); !errors.Is(err, Unknown) || h != nil {
				t.Fatal("unknown minted receipt", err)
			}
			if _, err := repository.LoadHandoff(context.Background()); !errors.Is(err, Unknown) {
				t.Fatal("sticky failure lost", err)
			}
			if _, err := repoFixture(d).LoadHandoff(context.Background()); !errors.Is(err, Unknown) {
				t.Fatal("unknown reopened", err)
			}
			if d.calls != 1 {
				t.Fatal("publication retried")
			}
		})
	}
}

func TestRepositoryRefusesHistoricalHostAndChildBeforeSuccessor(t *testing.T) {
	for _, identity := range []string{"host", "child"} {
		t.Run(identity, func(t *testing.T) {
			ctx := context.Background()
			disk := &memoryDisk{}
			repository := repoFixture(disk)
			var head *handoff.Head
			var err error
			r := recordFixture()
			head, _ = repository.LoadHandoff(ctx)
			for step := 0; step < 4; step++ {
				head, err = advance(ctx, repository, head.Digest, r)
				if err != nil {
					t.Fatal(err)
				}
				if step < 3 {
					r = nextRecord(t, r)
				}
			}
			successor := r.Consumption
			r = recordFixture()
			r.Publication.Binding = successor.NextBinding
			r.Publication.HandoffID = "handoff-2"
			r.Receipt.Write.Scope = successor.Next
			for step := 0; step < 3; step++ {
				head, err = advance(ctx, repository, head.Digest, r)
				if err != nil {
					t.Fatal(err)
				}
				r = nextRecord(t, r)
			}
			r.Consumption.Next.BackendGeneration = "generation-3"
			r.Consumption.NextBinding.BackendGeneration = "generation-3"
			r.Consumption.NextBinding.HostLifetimeID = "host-3"
			r.Consumption.NextBinding.ChildLaunchID = "child-3"
			r.Consumption.AttemptID = "attempt-3"
			if identity == "host" {
				r.Consumption.NextBinding.HostLifetimeID = "host-1"
			} else {
				r.Consumption.NextBinding.ChildLaunchID = "child-1"
			}
			// Adjacent identities are distinct; the bounded historical chain must veto.
			if err := r.Validate(); err != nil {
				t.Fatal(err)
			}
			if got, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
				PriorDigest: head.Digest,
				Record:      r,
			}); got != nil || !errors.Is(err, Refused) {
				t.Fatal("historical identity minted successor", err)
			}
			if disk.calls != 7 {
				t.Fatal("refused consumption appended", disk.calls)
			}
		})
	}
}

func TestRepositoryCrossBuildEmptyChainReopenAndCAS(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repository := repoFixture(d)
	r := recordFixture()
	for cycle := 1; cycle <= 2; cycle++ {
		head := publishRetirementHead(t, repository, r)
		if !head.EmptyRetirementChain {
			t.Fatal("empty prefix was not qualified")
		}
		before, calls := head.Digest, d.calls
		head.EmptyRetirementChain = false
		repository = repoFixture(d)
		head, err := repository.LoadHandoff(ctx)
		if err != nil || !head.EmptyRetirementChain || head.Digest != before {
			t.Fatal("derived fact was lost or caller mutation escaped", err)
		}
		next := nextBuildRecord(t, *head.Record, cycle+1, fmt.Sprintf("build-%d", cycle+1))
		if got, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: [32]byte{55},
			Record:      next,
		}); got != nil || !errors.Is(err, Refused) || d.calls != calls || d.fenced {
			t.Fatal("cross-build stale CAS appended or fenced", err)
		}
		published, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: before,
			Record:      next,
		})
		if err != nil || !published.EmptyRetirementChain || published.Record.Publication != r.Publication || published.Record.Consumption.NextBinding != next.Consumption.NextBinding {
			t.Fatal("cross-build publication changed build provenance", err)
		}
		loaded, err := repoFixture(d).LoadHandoff(ctx)
		if err != nil || loaded.Digest != published.Digest || !loaded.EmptyRetirementChain {
			t.Fatal("cross-build chain did not reopen", err)
		}
		r = historyRecord(next.Consumption.NextBinding, fmt.Sprintf("handoff-%d", cycle+1))
	}
	for _, raw := range d.records {
		if strings.Contains(string(raw), "EmptyRetirementChain") {
			t.Fatal("derived head fact changed persisted format")
		}
	}
}

func TestRepositoryCrossBuildPublicationUnknownStaysFenced(t *testing.T) {
	for _, fault := range []string{"partial", "lost", "late"} {
		t.Run(fault, func(t *testing.T) {
			d := &memoryDisk{}
			repository := repoFixture(d)
			head := publishRetirementHead(t, repository, recordFixture())
			next := nextBuildRecord(t, *head.Record, 2, "new-build")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d.fault = fault
			if fault == "late" {
				d.afterAppend = cancel
			}
			if got, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
				PriorDigest: head.Digest,
				Record:      next,
			}); got != nil || !errors.Is(err, Unknown) || !d.fenced {
				t.Fatal("uncertain cross-build publication admitted", err)
			}
			calls := d.calls
			d.fault, d.afterAppend = "", nil
			fresh := repoFixture(d)
			if got, err := fresh.LoadHandoff(context.Background()); got != nil || !errors.Is(err, Unknown) {
				t.Fatal("new repository forgot unknown", err)
			}
			next.Consumption.NextBinding.BuildID = "another-build"
			if got, err := fresh.PublishHandoff(context.Background(), repoport.HandoffParams{
				PriorDigest: head.Digest,
				Record:      next,
			}); got != nil || !errors.Is(err, Unknown) || d.calls != calls {
				t.Fatal("new build retried unknown publication", err)
			}
		})
	}
}

// memoryTerminal publishes Captured and Acknowledged and returns the
// Terminated record that may follow them.
func memoryTerminal(t *testing.T, repository *Repo) (*handoff.Head, handoff.Record) {
	t.Helper()
	ctx := context.Background()
	r := recordFixture()
	head, err := repository.LoadHandoff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 2; step++ {
		if head, err = repository.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: head.Digest,
			Record:      r,
		}); err != nil {
			t.Fatal(err)
		}
		r = nextRecord(t, r)
	}
	return head, r
}

// Publish never completes a Terminated stage; Prepare takes only that stage,
// over the exact head.
func TestRepositoryTerminatedStageIsOnlyPrepared(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repository := repoFixture(d)
	head, terminated := memoryTerminal(t, repository)
	if got, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
		PriorDigest: head.Digest,
		Record:      terminated,
	}); got != nil || !errors.Is(err, Refused) {
		t.Fatal("a terminal was published complete", err)
	}
	if got, err := repository.PrepareHandoff(ctx, repoport.HandoffParams{
		PriorDigest: head.Digest,
		Record:      *head.Record,
	}); got != nil || !errors.Is(err, Invalid) {
		t.Fatal("another stage was prepared", err)
	}
	if got, err := repository.PrepareHandoff(ctx, repoport.HandoffParams{
		PriorDigest: [32]byte{5},
		Record:      terminated,
	}); got != nil || !errors.Is(err, Refused) {
		t.Fatal("a terminal was prepared over another head", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := repository.PrepareHandoff(cancelled, repoport.HandoffParams{
		PriorDigest: head.Digest,
		Record:      terminated,
	}); got != nil || !errors.Is(err, Cancelled) {
		t.Fatal("a cancelled preparation ran", err)
	}
	if d.calls != 2 || len(d.records) != 2 || d.fenced {
		t.Fatal("a refusal wrote or fenced", d.calls, len(d.records), d.fenced)
	}
}

// Prepare writes only the attempt. Finalize verifies it, then writes its
// commit, once; the finalized stage is consumable.
func TestRepositoryFinalizeCompletesThePreparedStage(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repository := repoFixture(d)
	head, terminated := memoryTerminal(t, repository)
	step, err := repository.PrepareHandoff(ctx, repoport.HandoffParams{
		PriorDigest: head.Digest,
		Record:      terminated,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(d.events, ",") != "prepare" || len(d.records) != 2 || d.released != 0 {
		t.Fatal("preparation completed the stage", d.events, len(d.records))
	}
	done, err := step.Finalize(ctx)
	if err != nil || done.Record.Stage != handoff.Terminated || !done.EmptyRetirementChain {
		t.Fatal("the prepared stage was not completed", err)
	}
	if strings.Join(d.events, ",") != "prepare,verify,commit" || d.released != 1 {
		t.Fatal("the commit was not after the verification", d.events, d.released)
	}
	loaded, err := repository.LoadHandoff(ctx)
	if err != nil || loaded.Digest != done.Digest {
		t.Fatal("the completed head differs from the stored one", err)
	}
	if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Invalid) {
		t.Fatal("finalized twice", err)
	}
	if err := step.Abandon(ctx); !errors.Is(err, Invalid) || d.fenced || d.released != 1 {
		t.Fatal("a completed stage was abandoned", err, d.fenced)
	}
	if _, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
		PriorDigest: done.Digest,
		Record:      nextRecord(t, terminated),
	}); err != nil {
		t.Fatal("the finalized terminal was not consumable", err)
	}
}

// A preparation or completion that fails in any way is UNKNOWN, fences, writes
// no commit beyond the failed one, releases the attempt once and is not retried.
func TestRepositoryUnfinishedTerminalStaysUnknown(t *testing.T) {
	for _, fault := range []string{"prepare", "verify", "commit", "readback", "release", "cancelled", "late", "prefix-changed", "prefix-gone", "loaded", "published"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &memoryDisk{}
			repository := repoFixture(d)
			head, terminated := memoryTerminal(t, repository)
			if fault == "prepare" {
				d.fault = fault
				if step, err := repository.PrepareHandoff(ctx, repoport.HandoffParams{
					PriorDigest: head.Digest,
					Record:      terminated,
				}); step != nil || !errors.Is(err, Unknown) || !d.fenced {
					t.Fatal("a failed preparation was not unknown", err)
				}
				return
			}
			step, err := repository.PrepareHandoff(ctx, repoport.HandoffParams{
				PriorDigest: head.Digest,
				Record:      terminated,
			})
			if err != nil {
				t.Fatal(err)
			}
			switch fault {
			case "verify", "commit", "readback", "release":
				d.fault = fault
			case "cancelled":
				cancel()
			case "late":
				d.afterAppend = cancel
			case "prefix-changed":
				d.records[1] = d.records[0]
			case "prefix-gone":
				d.records = d.records[:1]
			case "loaded":
				if got, err := repository.LoadHandoff(ctx); got != nil || !errors.Is(err, Unknown) {
					t.Fatal("a provisional stage was readable", err)
				}
			case "published":
				if got, err := repository.PublishHandoff(ctx, repoport.HandoffParams{
					PriorDigest: head.Digest,
					Record:      terminated,
				}); got != nil || !errors.Is(err, Unknown) {
					t.Fatal("a stage passed the provisional one", err)
				}
			}
			records := len(d.records)
			if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Unknown) || !d.fenced {
				t.Fatal("an unfinished terminal was not unknown and fenced", err, d.fenced)
			}
			// Only a fault at or after the commit can leave a record behind.
			if fault != "readback" && fault != "release" && fault != "late" && len(d.records) != records {
				t.Fatal("a commit was written", records, len(d.records))
			}
			_ = repository.Close()
			if d.released != 1 {
				t.Fatal("the attempt was not released once", d.released)
			}
			if got, err := step.Finalize(context.Background()); got != nil || !errors.Is(err, Unknown) {
				t.Fatal("an unfinished terminal was retried", err)
			}
		})
	}
}

// A valid change of an older cycle leaves the current cycle's digests as they
// were. Finalize still refuses it: the prefix is not the one it prepared on.
func TestRepositoryFinalizeRefusesARewrittenOlderCycle(t *testing.T) {
	ctx := context.Background()
	d := &memoryDisk{}
	repository := repoFixture(d)
	head, err := repository.LoadHandoff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := recordFixture()
	for step := 0; step < 4; step++ {
		if head, err = advance(ctx, repository, head.Digest, r); err != nil {
			t.Fatal(step, err)
		}
		if step < 3 {
			r = nextRecord(t, r)
		}
	}
	consumed := r
	r = recordFixture()
	r.Publication.Binding = consumed.Consumption.NextBinding
	r.Publication.HandoffID = "handoff-2"
	r.Receipt.Write.Scope = consumed.Consumption.Next
	for step := 0; step < 2; step++ {
		if head, err = repository.PublishHandoff(ctx, repoport.HandoffParams{
			PriorDigest: head.Digest,
			Record:      r,
		}); err != nil {
			t.Fatal(step, err)
		}
		r = nextRecord(t, r)
	}
	step, err := repository.PrepareHandoff(ctx, repoport.HandoffParams{
		PriorDigest: head.Digest,
		Record:      r,
	})
	if err != nil {
		t.Fatal(err)
	}
	consumed.Consumption.AttemptID = "attempt-other"
	raw, err := encode(consumed)
	if err != nil {
		t.Fatal(err)
	}
	d.records[3] = raw
	if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Unknown) || !d.fenced || len(d.records) != 6 {
		t.Fatal("a terminal was completed over another prefix", err, d.fenced, len(d.records))
	}
}

// Abandon writes no commit and fences; Close releases an unsettled step without
// completing it, and reports a release it could not make.
func TestRepositoryAbandonAndCloseNeverComplete(t *testing.T) {
	for _, c := range []string{"abandon", "close", "close-fails"} {
		t.Run(c, func(t *testing.T) {
			ctx := context.Background()
			d := &memoryDisk{}
			repository := repoFixture(d)
			head, terminated := memoryTerminal(t, repository)
			step, err := repository.PrepareHandoff(ctx, repoport.HandoffParams{
				PriorDigest: head.Digest,
				Record:      terminated,
			})
			if err != nil {
				t.Fatal(err)
			}
			switch c {
			case "abandon":
				if err := step.Abandon(ctx); err != nil || !d.fenced || d.released != 1 {
					t.Fatal("abandonment did not fence and release", err, d.fenced, d.released)
				}
				if err := repository.Close(); err != nil {
					t.Fatal(err)
				}
			case "close":
				if err := repository.Close(); err != nil {
					t.Fatal(err)
				}
				if err := step.Abandon(ctx); !errors.Is(err, Unknown) {
					t.Fatal("abandoned after close", err)
				}
			case "close-fails":
				d.fault = "release"
				if err := repository.Close(); !errors.Is(err, Unknown) {
					t.Fatal("a failed release was not reported", err)
				}
			}
			if got, err := step.Finalize(ctx); got != nil || !errors.Is(err, Unknown) || len(d.records) != 2 || d.released != 1 {
				t.Fatal("an unsettled step was completed", err, len(d.records), d.released)
			}
		})
	}
}
