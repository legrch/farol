package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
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

func (j *retirementJournal) Retire(_ context.Context, w journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	j.retireCalls++
	j.retirement = journal.CopyRetirement(w)
	if j.retireHook != nil {
		j.retireHook()
	}
	r := &journal.RetirementReceipt{Write: journal.CopyRetirement(w), PublicationDigest: [32]byte{1}}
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

func retiringOwner(t *testing.T) (*Service, *retirementJournal, *browserFixture) {
	t.Helper()
	j, b := &retirementJournal{}, &browserFixture{}
	s, err := New(context.Background(), journal.Scope{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend"}, Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: &resultFixture{}, ResultBytesLimit: 1024, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	return s, j, b
}

func cleanCancelled(t *testing.T, s *Service, n string) *Handle {
	t.Helper()
	h := admit(t, s, n)
	if _, err := cancelOn(s, context.Background(), h, "cancel-"+n); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "cancel-" + n})
	return h
}

func receiptOf(t *testing.T, proof repo.CleanRetirement) journal.RetirementReceipt {
	t.Helper()
	var r journal.RetirementReceipt
	if err := proof.WithRetirement(context.Background(), func(value *journal.RetirementReceipt) error { r = *value; return nil }); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCleanRetirementRetainsExactWitnessAndKnownRevision(t *testing.T) {
	s, j, _ := retiringOwner(t)
	h := admit(t, s, "1")
	b := running(t, s, h)
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := finishOn(s, context.Background(), h, b, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("fixture answer")); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "result"})
	ackRev := s.revision
	evidence := turn.QuiescenceEvidence{Binding: b, ResultID: "result", Sequence: 93, Confirmed: true}
	applyOK(t, s, h, Change{Action: Settle, Quiescence: evidence})
	settleRev := s.revision
	applyOK(t, s, h, Change{Action: Release, Reservation: b.Reservation})
	releaseRev := s.revision
	// Duplicate ACK/event does not erase the original release prerequisites.
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "result"})
	later := evidence
	later.Sequence++
	applyOK(t, s, h, Change{Action: Settle, Quiescence: later})
	oldRev := s.revision
	proof, err := retired(s, context.Background())
	if err != nil || proof == nil || j.retireCalls != 1 {
		t.Fatal(proof, err)
	}
	r := receiptOf(t, proof)
	if r.Write.PreviousRevision != oldRev || r.Write.Revision != oldRev+1 || r.Write.Root != s.root || len(r.Write.Turns) != 1 {
		t.Fatal("wrong owner/revision", r)
	}
	got := r.Write.Turns[0]
	if got.Quiescence != evidence || got.AcknowledgedRevision != ackRev || got.SettledRevision != settleRev || got.ReleasedRevision != releaseRev {
		t.Fatal("synthesized or erased actual witness", got)
	}
	expectCurrent(t, h, false)
	if _, err := admitOn(s, context.Background(), route("2"), intentDigest); !errors.Is(err, Frozen) {
		t.Fatal("retired admission", err)
	}
	if _, err := retired(s, context.Background()); !errors.Is(err, Frozen) || j.retireCalls != 1 {
		t.Fatal("retirement replay", err)
	}
	r.Write.Turns[0].Binding.TaskEpoch++
	if receiptOf(t, proof).Write.Turns[0].Binding != h.fixed {
		t.Fatal("proof aliased callback copy")
	}
}

func TestFreezeRefusesNewEffectsButAllowsOriginalReplyAndCleanup(t *testing.T) {
	s, j, browser := retiringOwner(t)
	h := admit(t, s, "1")
	b := prepared(t, s, h)
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	before := j.count()
	if _, err := admitOn(s, context.Background(), route("2"), intentDigest); !errors.Is(err, Frozen) {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, Frozen) {
		t.Fatal(err)
	}
	if _, err := sendOn(s, context.Background(), h, "fixture prompt", 1000, "send-result"); !errors.Is(err, Frozen) {
		t.Fatal(err)
	}
	if j.count() != before {
		t.Fatal("frozen effect wrote intent")
	}
	if _, sends := browser.counts(); sends != 0 {
		t.Fatal("frozen Send executed")
	}
	if _, err := cancelOn(s, context.Background(), h, "cancel"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "cancel"})
	applyOK(t, s, h, Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: b, ResultID: "cancel", Sequence: 14, Confirmed: true}})
	applyOK(t, s, h, Change{Action: Release, Reservation: b.Reservation})
	if _, err := retired(s, context.Background()); err != nil {
		t.Fatal(err)
	}

	s, _, browser = retiringOwner(t)
	h = admit(t, s, "1")
	b = prepared(t, s, h)
	browser.sendHook = func(client.SendRequest) {
		if err := freezeOn(s, context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sendOn(s, context.Background(), h, "fixture prompt", 1000, "result"); err != nil {
		t.Fatal("original Send settlement blocked", err)
	}
	applyOK(t, s, h, Change{Action: Accept, Binding: b})
	applyOK(t, s, h, Change{Action: Delta, Binding: b, Sequence: 1})
	if _, err := applyOn(s, context.Background(), h, Change{Action: RequestComputer, Binding: b, CallID: "new-call"}); !errors.Is(err, Frozen) {
		t.Fatal("new Computer effect after freeze", err)
	}
}

func TestRetirementRequiresTerminalExplicitACKCleanupAndRelease(t *testing.T) {
	for _, missing := range []string{"result", "ack", "cleanup", "release", "witness"} {
		t.Run(missing, func(t *testing.T) {
			s, j, _ := retiringOwner(t)
			h := admit(t, s, "1")
			b := running(t, s, h)
			if missing != "result" {
				if _, err := finishOn(s, context.Background(), h, b, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, nil); err != nil {
					t.Fatal(err)
				}
				if missing != "ack" {
					applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "result"})
				}
				if missing != "cleanup" {
					applyOK(t, s, h, Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: b, ResultID: "result", Sequence: 70, Confirmed: true}})
				}
				if missing == "witness" {
					applyOK(t, s, h, Change{Action: Release, Reservation: b.Reservation})
					h.quiescence = turn.QuiescenceEvidence{} // corruption cannot be patched from settled=true
				}
			}
			if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Unsettled) || j.retireCalls != 0 {
				t.Fatal("incomplete owner retired", proof, err)
			}
			if _, err := admitOn(s, context.Background(), route("2"), intentDigest); !errors.Is(err, Frozen) {
				t.Fatal("preflight thawed admission", err)
			}
		})
	}
}

func TestRetirementCannotEraseUnknownPendingOrUnresolvedComputerCall(t *testing.T) {
	s, j, browser := retiringOwner(t)
	h := admit(t, s, "1")
	b := prepared(t, s, h)
	browser.sendFault = "unknown"
	if _, err := sendOn(s, context.Background(), h, "fixture prompt", 1000, "unknown"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "unknown"})
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Unsettled) || j.retireCalls != 0 {
		t.Fatal("unknown erased", proof, err)
	}

	s, j, _ = retiringOwner(t)
	h = admit(t, s, "1")
	j.hook = func(repo.JournalWrite) {
		if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Busy) {
			t.Fatal("pending owner retired", err)
		}
	}
	applyOK(t, s, h, Change{Action: Enqueue})
	if j.retireCalls != 0 {
		t.Fatal("pending retirement IO")
	}

	s, j, _ = retiringOwner(t)
	h = admit(t, s, "1")
	b = running(t, s, h)
	applyOK(t, s, h, Change{Action: RequestComputer, Binding: b, CallID: "actual-call"})
	if _, err := finishOn(s, context.Background(), h, b, turn.Result{ID: "failure", Outcome: turn.Failed, Code: "FAILED"}, nil); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "failure"})
	applyOK(t, s, h, Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: b, ResultID: "failure", Sequence: 4, Confirmed: true}})
	applyOK(t, s, h, Change{Action: Release, Reservation: b.Reservation})
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Unsettled) || j.retireCalls != 0 {
		t.Fatal("terminal snapshot erased unresolved call", err)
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
				if _, err := applyOn(s, context.Background(), h, Change{Action: Acknowledge, ResultID: "cancel-1"}); !errors.Is(err, Busy) {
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
			if proof, err := retired(s, ctx); proof != nil || !errors.Is(err, Unsettled) {
				t.Fatal("uncertain proof", proof, err)
			}
			if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Unsettled) || j.retireCalls != 1 {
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
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Unsettled) || j.retireCalls != 0 {
		t.Fatal("exhausted owner retired", err)
	}
}

// Pure service regression: a committed intent is not evidence of physical Send.
// All browser/journal/result ports are in-memory fixtures.
func TestFreezeBeforePhysicalSendRetainsKnownNotSent(t *testing.T) {
	for _, boundary := range []string{"unguarded-verification", "guarded-verification", "before-final-guard", "after-final-guard"} {
		t.Run(boundary, func(t *testing.T) {
			s, browser, _, _ := conversationOwner(t)
			ctx := context.Background()
			freeze := func() {
				t.Helper()
				if err := freezeOn(s, ctx); err != nil {
					t.Fatal(err)
				}
			}
			var c *Conversation
			var err error
			if boundary == "unguarded-verification" {
				c, err = createOn(s, ctx, input("1"))
			} else {
				c, err = promoteAuthorized(ctx, s, admit(t, s, "1"), input("1"), sendAuthorizationFunc(func(ctx context.Context, current capability.SendCurrent) error {
					if boundary == "before-final-guard" {
						freeze()
					}
					called := false
					err := current.WithCurrent(ctx, func(turn.TurnBinding) error { called = true; return nil })
					if boundary == "before-final-guard" {
						if err != Frozen || called {
							t.Fatal("frozen dispatch capability admitted callback", err)
						}
						if _, err := current.AccountSnapshot(ctx); err != Frozen {
							t.Fatal("frozen dispatch capability exposed account snapshot", err)
						}
					}
					if boundary == "after-final-guard" {
						freeze()
					}
					return err
				}))
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prepareOn(s, ctx, 100); err != nil {
				t.Fatal(err)
			}
			if boundary == "unguarded-verification" || boundary == "guarded-verification" {
				browser.verifyHook = func(*domainbrowser.SendVerification) { freeze() }
			}
			if err := c.Send(ctx, 100); err != nil {
				t.Fatal("known pre-Send freeze failed to settle", err)
			}
			if len(browser.sent) != 0 {
				t.Fatal("physical Send started after admissions froze")
			}
			result, err := c.Result(ctx)
			if err != nil || result == nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
				t.Fatal("known no-Send result lost", result, err)
			}
			if err := c.Send(ctx, 100); err != Frozen || len(browser.sent) != 0 {
				t.Fatal("frozen Send was retried", err)
			}
		})
	}
}

// CPU storage fixture; publication/physical roots are explicit fixtures, not
// evidence of native durability, child termination or restart permission.
type durableResultFixture struct {
	resultFixture
	publication   journal.ResultPublication
	stored        storeport.RetainRequest
	reads, fences int
	readFault     string
	readHook      func()
}

func TestGenericDurableResultCannotQualifyCompletedConversationRetirement(t *testing.T) {
	s, j, _ := retiringOwner(t)
	store := &durableResultFixture{publication: publicationFixture()}
	s.deps.Results = store
	h := admit(t, s, "1")
	b := running(t, s, h)
	r := turn.Result{ID: h.fixed.OperationID, Outcome: turn.Completed, Code: "PROVIDER_COMPLETED"}
	if _, err := finishOn(s, context.Background(), h, b, r, []byte("generic bytes")); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: r.ID})
	applyOK(t, s, h, Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: b, ResultID: r.ID, Sequence: 93, Confirmed: true}})
	applyOK(t, s, h, Change{Action: Release, Reservation: b.Reservation})
	if _, err := retired(s, context.Background()); !errors.Is(err, Unsettled) || j.retireCalls != 0 || store.reads != 0 {
		t.Fatal("generic terminal acquired conversation retirement", err)
	}
}

func publicationFixture() journal.ResultPublication {
	return journal.ResultPublication{Version: 1, Root: journal.Root{Device: 11, Inode: 23, OwnerUID: 501}, StorageRoot: journal.Root{Device: 11, Inode: 24, OwnerUID: 501}, Digest: [32]byte{5}, EncodedBytes: 1024}
}
func (d *durableResultFixture) Retain(ctx context.Context, r storeport.RetainRequest) (*storeport.RetainReceipt, error) {
	d.stored = r
	d.stored.Payload = append([]byte(nil), r.Payload...)
	receipt, err := d.resultFixture.Retain(ctx, r)
	if receipt != nil {
		receipt.Publication = d.publication
	}
	return receipt, err
}
func (d *durableResultFixture) Read(_ context.Context, r storeport.ResultRead) (*storeport.RetainRequest, error) {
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
func (d *durableResultFixture) Fence(context.Context) error {
	d.fences++
	return errors.New("fixture best-effort fence")
}

func durableConversationOwner(t *testing.T) (*Service, *conversationBrowser, *retirementJournal, *durableResultFixture) {
	t.Helper()
	b, j, r := &conversationBrowser{}, &retirementJournal{}, &durableResultFixture{publication: publicationFixture()}
	s, err := New(context.Background(), journal.Scope{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend"}, Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: r, ResultBytesLimit: OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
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
				store.hook = func(storeport.RetainRequest) { cancel() }
			}
			writes := j.count()
			if err := c.Observe(ctx, 100); !errors.Is(err, Unsettled) {
				t.Fatal("uncertain publication accepted", err)
			}
			if c.handle.retained != nil || j.count() != writes || store.fences != 1 {
				t.Fatal("late publication became committed")
			}
			if err := c.Observe(context.Background(), 100); !errors.Is(err, Unsettled) || store.calls != 1 || store.fences != 1 {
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
			if _, err := retired(s, ctx); !errors.Is(err, Unsettled) {
				t.Fatal("unreadable result became clean retirement", err)
			}
			if j.retireCalls != 0 || store.reads != 1 {
				t.Fatal("retirement written before result readback")
			}
			if _, err := retired(s, context.Background()); !errors.Is(err, Unsettled) || store.reads != 1 {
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
	if err := c.Observe(context.Background(), 100); !errors.Is(err, Unsettled) {
		t.Fatal("lost journal outcome accepted", err)
	}
	if store.calls != 1 || c.handle.retained != nil {
		t.Fatal("orphan durable bytes became known terminal")
	}
	if _, err := retired(s, context.Background()); !errors.Is(err, Unsettled) || j.retireCalls != 0 || store.reads != 0 {
		t.Fatal("orphan result supplied retirement", err)
	}
}

func TestRetirerBuildsAndRetiresOneFreshOwner(t *testing.T) {
	scope := journal.Scope{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend"}
	if origin, err := (Retirer{}).Retire(context.Background(), scope, nil, &retirementJournal{}); err != Invalid || origin != nil {
		t.Fatalf("missing gate = %v, %v", origin, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if origin, err := (Retirer{}).Retire(cancelled, scope, gate.New(), &retirementJournal{}); err != Cancelled || origin != nil {
		t.Fatalf("cancelled = %v, %v", origin, err)
	}
	j := &retirementJournal{}
	origin, err := (Retirer{}).Retire(context.Background(), scope, gate.New(), j)
	if err != nil || origin == nil || j.retireCalls != 1 {
		t.Fatalf("Retire = %v, %v after %d journal retirements", origin, err, j.retireCalls)
	}
}

// A freeze over an owner with a lost write still freezes, and says that the
// owner is unsettled.
func TestFreezeAdmissionsReportsAnUnsettledOwner(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	j.fault = "error"
	if _, err := createOn(s, context.Background(), input("1")); !errors.Is(err, Unsettled) {
		t.Fatal(err)
	}
	if err := freezeOn(s, context.Background()); !errors.Is(err, Unsettled) || !s.frozen {
		t.Fatal(err, s.frozen)
	}
}

// strandedOwner has a settled conversation whose successor was admitted and
// never queued; the turn that held the journal against it is settled too.
func strandedOwner(t *testing.T) (*Service, *retirementJournal, *Conversation, *Conversation) {
	t.Helper()
	s, b, j, _ := durableConversationOwner(t)
	previous, in := completedFirst(t, s, b)
	stranded := unqueuedFollow(t, s, &j.journalFixture, previous, in)
	j.hook = nil
	other := s.handles[route("other").OperationID]
	if _, err := cancelOn(s, context.Background(), other, "cancel-other"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, other, Change{Action: Acknowledge, ResultID: "cancel-other"})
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
			s.deps.Gate = &unlockGate{Gate: gate, released: func() {
				if !frozen && s.pending == nil && s.handles[secondFollowInput().Binding.OperationID] != nil {
					frozen = true
					if err := freezeOn(s, ctx); err != nil {
						t.Fatal(err)
					}
				}
			}}
			latest, err := followOn(s, ctx, previous, secondFollowInput())
			s.deps.Gate = gate
			if latest == nil || err != Frozen {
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
				written = append(written, w.Entry.Binding.OperationID+" "+w.Entry.Kind)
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
				stranded *Conversation
				refusal  error
			}{{replaced, Unavailable}, {latest, Frozen}} {
				h := c.stranded.handle
				n := slices.IndexFunc(turns, func(item journal.RetirementTurn) bool { return item.Binding == h.fixed })
				outcome := turn.Result{ID: h.fixed.OperationID, Outcome: turn.CancelledOutcome, Code: "NOT_DISPATCHED"}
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
		if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Unsettled) {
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
	if proof, err := retired(s, ctx); proof != nil || err != Unsettled || j.retireCalls != 0 || s.unknown {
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

func TestRetirementLeavesATurnThatIsStillBeingQueued(t *testing.T) {
	s, b, j, _ := durableConversationOwner(t)
	ctx := context.Background()
	previous, in := completedFirst(t, s, b)
	gate := s.deps.Gate
	asked := false
	s.deps.Gate = &unlockGate{Gate: gate, released: func() {
		if !asked && s.pending == nil && s.handles[in.Binding.OperationID] != nil {
			asked = true
			before := j.count()
			if _, err := retired(s, ctx); !errors.Is(err, Unsettled) || j.count() != before || j.retireCalls != 0 {
				t.Fatal("a turn still being queued was settled", err)
			}
		}
	}}
	if _, err := followOn(s, ctx, previous, in); !asked || err != Frozen {
		t.Fatal(asked, err)
	}
}

// retired keeps the operation's value shape for the cases and holds its
// contract: a refusal has no result, anything else has a retirement.
func retired(s *Service, ctx context.Context) (repo.CleanRetirement, error) {
	out, err := s.Retire(ctx, RetireCommand{})
	if (out == nil) == (err == nil) {
		panic("retirement result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out.Retirement, nil
}
