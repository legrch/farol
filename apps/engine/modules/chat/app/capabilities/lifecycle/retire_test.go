package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
)

// CPU port fixtures exercise the real owner. They do not qualify filesystem,
// process exit, host receipt retention, browser cleanup origin or durability.
type retirementJournal struct {
	journalFixture
	retireCalls int
	retireFault string
	retireHook  func()
	retirement  journal.RetirementWrite
}

func (j *retirementJournal) RetireJournal(_ context.Context, w journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	j.retireCalls++
	j.retirement = journal.CopyRetirement(w)
	if j.retireHook != nil {
		j.retireHook()
	}
	r := &journal.RetirementReceipt{
		Write:             journal.CopyRetirement(w),
		PublicationDigest: [32]byte{1},
	}
	switch j.retireFault {
	case "error":
		return nil, errors.New("fixture lost retirement reply")
	case "nil":
		return nil, nil
	case "root":
		r.Write.Root.Inode++
	case "scope":
		r.Write.Scope.BackendGeneration = "other"
	case "revision":
		r.Write.Revision++
	case "turn":
		r.Write.Turns[0].AcknowledgedRevision++
	case "digest":
		r.PublicationDigest = [32]byte{}
	}
	return r, nil
}

func retiringOwner(t *testing.T) (*Capability, *retirementJournal, *browserFixture) {
	t.Helper()
	j, b := &retirementJournal{}, &browserFixture{}
	s, err := New(context.Background(), journal.Scope{
		ProfileID:         "fixture-profile",
		BackendGeneration: "fixture-backend",
	}, Deps{
		Gate:             &sync.Mutex{},
		Journal:          j,
		Browser:          b,
		Results:          &resultFixture{},
		ResultBytesLimit: 1024,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, j, b
}

func cleanCancelled(t *testing.T, s *Capability, n string) *handle {
	t.Helper()
	h := admit(t, s, n)
	if _, err := cancelOn(s, context.Background(), h, "cancel-"+n); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, acknowledge("cancel-"+n))
	return h
}

func receiptOf(t *testing.T, proof repoport.CleanRetirement) journal.RetirementReceipt {
	t.Helper()
	var r journal.RetirementReceipt
	if err := proof.WithRetirement(context.Background(), func(value *journal.RetirementReceipt) error { r = *value; return nil }); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRetirementRequiresTerminalExplicitACKCleanupAndRelease(t *testing.T) {
	for _, missing := range []string{"result", "ack", "cleanup", "release", "witness"} {
		t.Run(missing, func(t *testing.T) {
			s, j, _ := retiringOwner(t)
			h := admit(t, s, "1")
			b := running(t, s, h)
			if missing != "result" {
				if _, err := finishOn(s, context.Background(), h, b, turn.Result{
					ID:      "result",
					Outcome: turn.Completed,
					Code:    "COMPLETED",
				}, nil); err != nil {
					t.Fatal(err)
				}
				if missing != "ack" {
					applyOK(t, s, h, acknowledge("result"))
				}
				if missing != "cleanup" {
					applyOK(t, s, h, settle(turn.QuiescenceEvidence{
						Binding:   b,
						ResultID:  "result",
						Sequence:  70,
						Confirmed: true,
					}))
				}
				if missing == "witness" {
					applyOK(t, s, h, release(b.Reservation))
					h.quiescence = turn.QuiescenceEvidence{} // corruption cannot be patched from settled=true
				}
			}
			if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || j.retireCalls != 0 {
				t.Fatal("incomplete owner retired", proof, err)
			}
			if _, err := admitOn(s, context.Background(), route("2"), intentDigest); !errors.Is(err, domain.ErrLifecycleFrozen) {
				t.Fatal("preflight thawed admission", err)
			}
		})
	}
}

func TestRetirementCannotEraseUnknownPendingOrUnresolvedComputerCall(t *testing.T) {
	s, j, browser := retiringOwner(t)
	h := admit(t, s, "1")
	prepared(t, s, h)
	browser.sendFault = "unknown"
	if _, err := sendOn(s, context.Background(), h, "fixture prompt", 1000, "unknown"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, acknowledge("unknown"))
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || j.retireCalls != 0 {
		t.Fatal("unknown erased", proof, err)
	}

	s, j, _ = retiringOwner(t)
	h = admit(t, s, "1")
	j.hook = func(repoport.JournalWrite) {
		if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleBusy) {
			t.Fatal("pending owner retired", err)
		}
	}
	applyOK(t, s, h, enqueue())
	if j.retireCalls != 0 {
		t.Fatal("pending retirement IO")
	}
}

func TestRetirementFailureCancellationOrLateReceiptNeverMintsProof(t *testing.T) {
	for _, fault := range []string{"error", "nil", "root", "scope", "revision", "turn", "digest", "cancel", "fence"} {
		t.Run(fault, func(t *testing.T) {
			s, j, _ := retiringOwner(t)
			h := cleanCancelled(t, s, "1")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			j.retireFault = fault
			j.retireHook = func() {
				expectUnavailable(t, h)
				if _, err := applyOn(s, context.Background(), h, acknowledge("cancel-1")); !errors.Is(err, domain.ErrLifecycleBusy) {
					t.Fatal("effect during retirement", err)
				}
				if fault == "cancel" {
					cancel()
				}
				if fault == "fence" {
					s.deps.Gate.Lock()
					s.fence++
					s.deps.Gate.Unlock()
				}
			}
			if proof, err := retired(s, ctx); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal("uncertain proof", proof, err)
			}
			if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || j.retireCalls != 1 {
				t.Fatal("retirement retry", proof, err)
			}
			expectUnavailable(t, h)
		})
	}
}

func TestEmptyAndUnreservedCancelledOwnersCanRetireWithoutFabricatedCleanup(t *testing.T) {
	for _, empty := range []bool{true, false} {
		s, j, _ := retiringOwner(t)
		if !empty {
			cleanCancelled(t, s, "1")
		}
		proof, err := retired(s, context.Background())
		if err != nil {
			t.Fatal(err)
		}
		r := receiptOf(t, proof)
		if j.retireCalls != 1 || r.Write.Turns == nil {
			t.Fatal("missing explicit empty ledger")
		}
		if !empty && (r.Write.Turns[0].SettledRevision != 0 || r.Write.Turns[0].Quiescence != (turn.QuiescenceEvidence{})) {
			t.Fatal("fabricated cleanup")
		}
	}
	s, j, _ := retiringOwner(t)
	s.fence = math.MaxUint64
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || j.retireCalls != 0 {
		t.Fatal("exhausted owner retired", err)
	}
}

// CPU storage fixture; publication/physical roots are explicit fixtures, not
// evidence of native durability, child termination or restart permission.
type durableResultFixture struct {
	resultFixture
	publication journal.ResultPublication
	stored      repoport.RetainResultParams
	reads       int
	fences      int
	readFault   string
	readHook    func()
}

func TestGenericDurableResultCannotQualifyCompletedConversationRetirement(t *testing.T) {
	s, j, _ := retiringOwner(t)
	store := &durableResultFixture{publication: publicationFixture()}
	s.deps.Results = store
	h := admit(t, s, "1")
	b := running(t, s, h)
	r := turn.Result{
		ID:      h.fixed.OperationID,
		Outcome: turn.Completed,
		Code:    "PROVIDER_COMPLETED",
	}
	if _, err := finishOn(s, context.Background(), h, b, r, []byte("generic bytes")); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, acknowledge(r.ID))
	applyOK(t, s, h, settle(turn.QuiescenceEvidence{
		Binding:   b,
		ResultID:  r.ID,
		Sequence:  93,
		Confirmed: true,
	}))
	applyOK(t, s, h, release(b.Reservation))
	if _, err := retired(s, context.Background()); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.retireCalls != 0 || store.reads != 0 {
		t.Fatal("generic terminal acquired conversation retirement", err)
	}
}

func publicationFixture() journal.ResultPublication {
	return journal.ResultPublication{
		Version: 1,
		Root: journal.Root{
			Device:   11,
			Inode:    23,
			OwnerUID: 501,
		},
		StorageRoot: journal.Root{
			Device:   11,
			Inode:    24,
			OwnerUID: 501,
		},
		Digest:       [32]byte{5},
		EncodedBytes: 1024,
	}
}
func (d *durableResultFixture) RetainResult(ctx context.Context, r repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	d.stored = r
	d.stored.Payload = append([]byte(nil), r.Payload...)
	receipt, err := d.resultFixture.RetainResult(ctx, r)
	if receipt != nil {
		receipt.Publication = d.publication
	}
	return receipt, err
}
func (d *durableResultFixture) ReadResult(_ context.Context, r repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	d.reads++
	if d.readHook != nil {
		d.readHook()
	}
	if r.Binding != d.stored.Binding || r.Result != d.stored.Result || r.Publication != d.publication {
		return nil, errors.New("fixture crossed reference")
	}
	out := d.stored
	out.Payload = append([]byte(nil), d.stored.Payload...)
	switch d.readFault {
	case "error":
		return nil, errors.New("fixture unavailable")
	case "nil":
		return nil, nil
	case "binding":
		out.Binding.TaskEpoch++
	case "result":
		out.Result.ID = "other"
	case "metadata":
		out.Conversation.ProviderReplyID = "other"
	case "bytes":
		out.Payload = append(out.Payload, 'x')
	case "changed-text":
		out.Payload[0] = 'X'
	}
	return &out, nil
}
func (d *durableResultFixture) FenceResults(context.Context) error {
	d.fences++
	return errors.New("fixture best-effort fence")
}

func durableConversationOwner(t *testing.T) (*Capability, *conversationBrowser, *retirementJournal, *durableResultFixture) {
	t.Helper()
	b, j, r := &conversationBrowser{}, &retirementJournal{}, &durableResultFixture{publication: publicationFixture()}
	s, err := New(context.Background(), journal.Scope{
		ProfileID:         "fixture-profile",
		BackendGeneration: "fixture-backend",
	}, Deps{
		Gate:             &sync.Mutex{},
		Journal:          j,
		Browser:          b,
		Results:          r,
		ResultBytesLimit: OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, b, j, r
}

func TestDurablePublicationJoinsOriginalTerminalJournalAndRetirement(t *testing.T) {
	s, b, j, store := durableConversationOwner(t)
	c, _ := completedFirst(t, s, b)
	terminalCount := 0
	for _, write := range j.writes {
		if write.Entry.Kind == "finish" {
			terminalCount++
			if write.Entry.ResultPublication != store.publication {
				t.Fatal("terminal lost exact publication")
			}
		} else if write.Entry.ResultPublication != (journal.ResultPublication{}) {
			t.Fatal("publication attached to nonterminal transition")
		}
	}
	if terminalCount != 1 || c.handle.retained == nil || c.handle.retained.Publication != store.publication {
		t.Fatal("live publication not committed")
	}
	proof, err := retired(s, context.Background())
	if err != nil {
		t.Fatal(err)
	}
	known := receiptOf(t, proof)
	if store.reads != 1 || known.Write.Turns[0].ResultPublication != store.publication || j.retireCalls != 1 || store.fences != 0 {
		t.Fatal("retirement lost known readback")
	}
}

func TestDurablePublicationMissingCrossedOrLateReplyStaysUnknown(t *testing.T) {
	for _, fault := range []string{"zero", "root", "digest", "version", "size", "lost", "late"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, store := durableConversationOwner(t)
			c, _ := createPrepared(t, s)
			b.events = observations("user", "reply", "answer")
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			observeOK(t, c)
			observeOK(t, c)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "zero":
				store.publication = journal.ResultPublication{}
			case "root":
				store.publication.Root.Inode++
			case "digest":
				store.publication.Digest = [32]byte{}
			case "version":
				store.publication.Version++
			case "size":
				store.publication.EncodedBytes = journal.MaxResultRecordBytes + 1
			case "lost":
				store.fault = "error"
			case "late":
				store.hook = func(repoport.RetainResultParams) { cancel() }
			}
			writes := j.count()
			if err := c.Observe(ctx, 100); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal("uncertain publication accepted", err)
			}
			if c.handle.retained != nil || j.count() != writes || store.fences != 1 {
				t.Fatal("late publication became committed")
			}
			if err := c.Observe(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) || store.calls != 1 || store.fences != 1 {
				t.Fatal("uncertainty retried")
			}
		})
	}
}

func TestRetirementUnreadablePublicationRefusesBeforeJournalRetire(t *testing.T) {
	for _, fault := range []string{"error", "nil", "binding", "result", "metadata", "bytes", "changed-text", "late"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, store := durableConversationOwner(t)
			completedFirst(t, s, b)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store.readFault = fault
			if fault == "late" {
				store.readHook = cancel
			}
			if _, err := retired(s, ctx); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal("unreadable result became clean retirement", err)
			}
			if j.retireCalls != 0 || store.reads != 1 {
				t.Fatal("retirement written before result readback")
			}
			if _, err := retired(s, context.Background()); !errors.Is(err, domain.ErrLifecycleUnsettled) || store.reads != 1 {
				t.Fatal("uncertain readback retried", err)
			}
		})
	}
}

func TestDurableBytesWithoutKnownTerminalJournalNeverBecomeRetirement(t *testing.T) {
	s, b, j, store := durableConversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user", "reply", "answer")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	j.fault = "error"
	if err := c.Observe(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("lost journal outcome accepted", err)
	}
	if store.calls != 1 || c.handle.retained != nil {
		t.Fatal("orphan durable bytes became known terminal")
	}
	if _, err := retired(s, context.Background()); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.retireCalls != 0 || store.reads != 0 {
		t.Fatal("orphan result supplied retirement", err)
	}
}

// A freeze over an owner with a lost write still freezes, and says that the
// owner is unsettled.
func TestFreezeAdmissionsReportsAnUnsettledOwner(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	j.fault = "error"
	if _, err := createOn(s, context.Background(), input("1")); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal(err)
	}
	if err := freezeOn(s, context.Background()); !errors.Is(err, domain.ErrLifecycleUnsettled) || !s.frozen {
		t.Fatal(err, s.frozen)
	}
}

// strandedOwner has a settled conversation whose successor was admitted and
// never queued; the turn that held the journal against it is settled too.
func strandedOwner(t *testing.T) (*Capability, *retirementJournal, *liveConversation, *liveConversation) {
	t.Helper()
	s, b, j, _ := durableConversationOwner(t)
	previous, in := completedFirst(t, s, b)
	stranded := unqueuedFollow(t, s, &j.journalFixture, previous, in)
	j.hook = nil
	other := s.handles[route("other").OperationID]
	if _, err := cancelOn(s, context.Background(), other, "cancel-other"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, other, acknowledge("cancel-other"))
	return s, j, previous, stranded
}

// Nothing will start a turn that was never queued, replaced or not, so its
// outcome is known: retirement records it cancelled, one write at a time.
func TestRetirementRecordsTurnsThatWereNeverQueued(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%t", cancelled), func(t *testing.T) {
			s, j, previous, replaced := strandedOwner(t)
			ctx := context.Background()
			if cancelled {
				if _, err := cancelOn(s, ctx, replaced.handle, replaced.handle.fixed.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			// The successor that takes its place meets the freeze of a quit.
			gate := s.deps.Gate
			frozen := false
			s.deps.Gate = &unlockGate{
				Gate: gate,
				released: func() {
					if !frozen && s.pending == nil && s.handles[secondFollowInput().Binding.OperationID] != nil {
						frozen = true
						if err := freezeOn(s, ctx); err != nil {
							t.Fatal(err)
						}
					}
				},
			}
			latest, err := followOn(s, ctx, previous, secondFollowInput())
			s.deps.Gate = gate
			if latest == nil || err != domain.ErrLifecycleFrozen {
				t.Fatal("the second Follow was not left unqueued", latest, err)
			}
			before := j.count()
			if err := freezeOn(s, ctx); err != nil || j.count() != before {
				t.Fatal("freezing alone recorded something", err)
			}
			proof, err := retired(s, ctx)
			if err != nil {
				t.Fatal("never queued turns blocked retirement", err)
			}
			var written []string
			for _, w := range j.writes[before:] {
				written = append(written, w.Entry.Binding.OperationID+" "+string(w.Entry.Kind))
			}
			want := []string{"operation-2 cancel", "operation-2 acknowledge", "operation-3 cancel", "operation-3 acknowledge"}
			if cancelled {
				want = want[1:]
			}
			if !slices.Equal(written, want) {
				t.Fatal(written)
			}
			turns := receiptOf(t, proof).Write.Turns
			for _, c := range []struct {
				stranded *liveConversation
				refusal  error
			}{{replaced, domain.ErrLifecycleUnavailable}, {latest, domain.ErrLifecycleFrozen}} {
				h := c.stranded.handle
				n := slices.IndexFunc(turns, func(item journal.RetirementTurn) bool { return item.Binding == h.fixed })
				outcome := turn.Result{
					ID:      h.fixed.OperationID,
					Outcome: turn.CancelledOutcome,
					Code:    "NOT_DISPATCHED",
				}
				if n < 0 || turns[n].Snapshot.Result != outcome || turns[n].Snapshot.Reserved || turns[n].ReleasedRevision != 0 || turns[n].AcknowledgedRevision == 0 || h.unqueued != c.refusal {
					t.Fatal("wrong record of a never queued turn", n, turns, h.unqueued)
				}
			}
		})
	}
}

func TestRetirementDoesNotRepeatAnUnconfirmedSettlement(t *testing.T) {
	s, j, _, _ := strandedOwner(t)
	before := j.count()
	j.fault = "error"
	for range 2 {
		if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
			t.Fatal("unconfirmed settlement supplied retirement", err)
		}
		j.fault = ""
		if j.count() != before+1 || j.retireCalls != 0 {
			t.Fatal("the unconfirmed write was repeated or passed", j.count()-before, j.retireCalls)
		}
	}
}

// A retirement that another turn holds off leaves an owner that is still read.
func TestRetirementEndsAQueuedTurnTogetherWithItsFrame(t *testing.T) {
	s, _, j, _ := durableConversationOwner(t)
	ctx := context.Background()
	createPrepared(t, s)
	queued, err := createOn(s, ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	if proof, err := retired(s, ctx); proof != nil || err != domain.ErrLifecycleUnsettled || j.retireCalls != 0 || s.unknown {
		t.Fatal(proof, err, s.unknown)
	}
	result, err := queued.Result(ctx)
	if err != nil || result.Code != "NOT_DISPATCHED" || !result.Acknowledged || queued.handle.prompt != "" {
		t.Fatal(result, err)
	}
	if frames, err := queued.Events(ctx, 0); err != nil || len(frames) == 0 || frames[len(frames)-1].Kind != stream.Terminal {
		t.Fatal("the turn has ended without its frame", frames, err)
	}
}

func TestRetirementResumesOnlyTheQueuedTurnsMissingAcknowledgement(t *testing.T) {
	s, _, j, _ := durableConversationOwner(t)
	ctx := context.Background()
	queued, err := createOn(s, ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	other := admit(t, s, "2")
	if _, err := cancelOn(s, ctx, other, "cancel-2"); err != nil {
		t.Fatal(err)
	}
	before := j.count()
	gate := s.deps.Gate
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	j.hook = func(w repoport.JournalWrite) {
		if w.Entry.Binding == other.fixed {
			close(entered)
			<-release
		}
	}
	s.deps.Gate = &unlockGate{
		Gate: gate,
		released: func() {
			if j.count() == before+1 && s.pending == nil {
				go func() {
					_, err := other.transition(ctx, acknowledge("cancel-2"))
					done <- err
				}()
				<-entered
			}
		},
	}
	proof, err := retired(s, ctx)
	close(release)
	if writeErr := <-done; writeErr != nil || proof != nil || err != domain.ErrLifecycleBusy {
		t.Fatal("expected an interrupted acknowledgement", writeErr, err)
	}
	s.deps.Gate = gate
	proof, err = retired(s, ctx)
	if err != nil {
		t.Fatal("retirement did not resume the acknowledgement", err)
	}
	var kinds []string
	for _, w := range j.writes[before:] {
		if w.Entry.Binding == queued.handle.fixed {
			kinds = append(kinds, string(w.Entry.Kind))
		}
	}
	turns := receiptOf(t, proof).Write.Turns
	n := slices.IndexFunc(turns, func(item journal.RetirementTurn) bool { return item.Binding == queued.handle.fixed })
	if !slices.Equal(kinds, []string{"cancel", "acknowledge"}) || n < 0 || !turns[n].Snapshot.DeliveryAcknowledged || turns[n].AcknowledgedRevision != j.writes[before+2].Revision {
		t.Fatal("incomplete retirement", kinds, turns)
	}
}

func TestRetirementLeavesATurnThatIsStillBeingQueued(t *testing.T) {
	s, b, j, _ := durableConversationOwner(t)
	ctx := context.Background()
	previous, in := completedFirst(t, s, b)
	gate := s.deps.Gate
	asked := false
	s.deps.Gate = &unlockGate{
		Gate: gate,
		released: func() {
			if !asked && s.pending == nil && s.handles[in.Binding.OperationID] != nil {
				asked = true
				before := j.count()
				if _, err := retired(s, ctx); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != before || j.retireCalls != 0 {
					t.Fatal("a turn still being queued was settled", err)
				}
			}
		},
	}
	if _, err := followOn(s, ctx, previous, in); !asked || err != domain.ErrLifecycleFrozen {
		t.Fatal(asked, err)
	}
}

// retired returns the original proof only on success.
func retired(s *Capability, ctx context.Context) (repoport.CleanRetirement, error) {
	out, err := s.Retire(ctx)
	if (out == nil) == (err == nil) {
		panic("retirement result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// No step settles a reservation whose document was never bound.
func TestAReservedTurnWithoutADocumentCannotRetire(t *testing.T) {
	s, j, _ := retiringOwner(t)
	h := admit(t, s, "1")
	applyOK(t, s, h, enqueue())
	identity := h.fixed.Identity()
	if _, err := s.queue.Reserve(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.queue.Cancel(identity, "cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.queue.Acknowledge(identity, "cancel"); err != nil {
		t.Fatal(err)
	}
	h.closed, h.ackRevision, h.settledRevision, h.releasedRevision = true, 1, 2, 3
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || j.retireCalls != 0 {
		t.Fatal("an unbound reservation retired", proof, err)
	}
}

func TestPendingWriteWithdrawsBeforeIOAndLateCommitCannotUndoCancel(t *testing.T) {
	t.Run("late cancellation during the next admission", lateCancellationLeavesTheNextWriterAlone)

	s, j, _, _ := holder(t)
	h := admit(t, s, "1")
	entered, release := make(chan struct{}), make(chan struct{})
	j.hook = func(w repoport.JournalWrite) {
		if w.Entry.Kind == "enqueue" {
			close(entered)
			<-release
		}
	}
	done := make(chan error, 1)
	go func() { _, err := applyOn(s, context.Background(), h, enqueue()); done <- err }()
	<-entered
	expectUnavailable(t, h)
	if view, err := s.queue.Snapshot(h.fixed.Identity()); err != nil || view.Phase != turn.Admitted {
		t.Fatal("uncommitted candidate published", view, err)
	}
	if _, err := applyOn(s, context.Background(), h, enqueue()); !errors.Is(err, domain.ErrLifecycleBusy) {
		t.Fatal("parallel journal writer", err)
	}
	if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("pending cancel became settled absence", err)
	}
	close(release)
	if err := <-done; !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("late commit won", err)
	}
	expectUnavailable(t, h)
	if j.count() != 2 || s.revision != 1 {
		t.Fatal("late commit changed live revision")
	}
	if _, err := admitOn(s, context.Background(), route("1"), intentDigest); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("rebound after revoke", err)
	}
}

func TestCancelBeforeAndAfterSendPreservesConservativeLifecycle(t *testing.T) {
	for _, sent := range []bool{false, true} {
		t.Run(fmt.Sprint(sent), func(t *testing.T) {
			s, _, _, _ := holder(t)
			h := admit(t, s, "1")
			binding := prepared(t, s, h)
			if sent {
				if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failure"); err != nil {
					t.Fatal(err)
				}
			}
			view, err := cancelOn(s, context.Background(), h, "cancel")
			if err != nil {
				t.Fatal(err)
			}
			if sent {
				if view.Phase != turn.Unknown {
					t.Fatal(view)
				}
				expectUnavailable(t, h)
			} else {
				if view.Phase != turn.Cancelled || view.LifecycleSettled {
					t.Fatal(view)
				}
				expectCurrent(t, h, false)
				applyOK(t, s, h, acknowledge("cancel"))
				applyOK(t, s, h, settle(turn.QuiescenceEvidence{
					Binding:   binding,
					ResultID:  "cancel",
					Sequence:  1,
					Confirmed: true,
				}))
				applyOK(t, s, h, release(binding.Reservation))
			}
		})
	}
}

func lateCancellationLeavesTheNextWriterAlone(t *testing.T) {
	s, j, _, _ := holder(t)
	ctx := context.Background()
	old := admit(t, s, "1")
	if _, err := cancelOn(s, ctx, old, "cancel"); err != nil {
		t.Fatal(err)
	}
	j.hook = func(w repoport.JournalWrite) {
		if _, err := cancelOn(s, ctx, old, "late"); err != domain.ErrTurnTransition {
			t.Fatal("late cancellation reached another turn", err)
		}
	}
	next := admit(t, s, "2")
	expectCurrent(t, next, true)
	if s.unknown || j.count() != 3 {
		t.Fatal("the next admission lost its journal write")
	}
}
