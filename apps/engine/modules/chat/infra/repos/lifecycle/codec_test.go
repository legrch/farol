package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	retirementrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/retirement"
)

const codecProviderCID = "fixture-provider-conversation"
const codecFixturePrompt = "fixture transient prompt"
const codecFixtureAnswer = "fixture transient answer"

// Real Service and Repository, CPU-only storage/browser doubles. These fixtures
// prove codec/lifecycle parity, never DOM controls, native durability or recovery.
type providerCodecBrowser struct {
	sends           int
	waitAfterAccept bool
}

func (*providerCodecBrowser) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	b := turn.Binding{
		Reservation: r.Lease,
		Document: turn.Document{
			ProviderState:      turn.ProviderHome,
			ViewID:             "fixture-view",
			ViewGeneration:     r.Lease.Generation,
			DocumentGeneration: r.Lease.Generation,
		},
	}
	saved := r.Target.Mode == conversation.OwnedSaved
	if saved {
		b.Document.ProviderState, b.Document.ConversationID = turn.ProviderBound, r.Target.ConversationID
	}
	return &clientport.PrepareResult{
		Binding:   b,
		Saved:     saved,
		Readiness: clientport.Ready,
	}, nil
}
func (*providerCodecBrowser) VerifySend(r browser.VerifySendCommand) (*browser.SendVerification, error) {
	return &browser.SendVerification{
		Binding:            r.Binding,
		Pinned:             r.Requested,
		Required:           r.Required,
		IntentDigest:       r.IntentDigest,
		EvidenceID:         "fixture-verification-" + r.Binding.Reservation.Identity.OperationID,
		PreviousUserTurnID: r.PreviousUserTurnID,
		PreviousReplyID:    r.PreviousReplyID,
		Observed: selection.Facts{
			ObservedAtMillis: 42,
			Model: selection.ControlFact{
				Value:   "fixture-model",
				Literal: "Fixture model",
				Source:  selection.FactPublicControl,
			},
			Effort: selection.ControlFact{
				Value:   "low",
				Literal: "Low",
				Source:  selection.FactPublicControl,
			},
		},
	}, nil
}
func (b *providerCodecBrowser) Send(r browser.SendCommand) (*clientport.SendResult, error) {
	b.sends++
	return &clientport.SendResult{
		Binding:        r.Binding,
		VerificationID: r.Verification.EvidenceID,
		Status:         clientport.Submitted,
	}, nil
}
func (b *providerCodecBrowser) Observe(r browser.ObserveCommand) (*browser.ObserveResponse, error) {
	e := browser.Observation{
		Binding:    r.Binding,
		Sequence:   r.AfterSequence + 1,
		UserTurnID: "user-" + r.Binding.Reservation.Identity.OperationID,
	}
	if b.waitAfterAccept && r.AfterSequence == 1 {
		e.Kind = browser.AwaitingOwner
		return &browser.ObserveResponse{Events: []browser.Observation{e}}, nil
	}
	if b.waitAfterAccept && r.AfterSequence > 1 {
		r.AfterSequence--
	}
	switch r.AfterSequence {
	case 0:
		e.Kind = browser.Accepted
		if r.Binding.Document.ProviderState == turn.ProviderHome {
			e.ProviderConversationID = codecProviderCID
		}
	case 1:
		e.Kind, e.ReplyID, e.SegmentID, e.Text = browser.AnswerDelta, "reply-"+r.Binding.Reservation.Identity.OperationID, "fixture-segment", codecFixtureAnswer
	case 2:
		e.Kind, e.ReplyID = browser.Completed, "reply-"+r.Binding.Reservation.Identity.OperationID
	case 3:
		e.Kind, e.ReplyID = browser.Quiescent, "reply-"+r.Binding.Reservation.Identity.OperationID
	default:
		return &browser.ObserveResponse{}, nil
	}
	return &browser.ObserveResponse{Events: []browser.Observation{e}}, nil
}

func homeCodecOwner(t *testing.T) (*Repo, *physicalFixture, *lifecyclecap.Capability, *providerCodecBrowser, capabilityport.LiveConversation, conversation.Input) {
	t.Helper()
	ctx := context.Background()
	p := &physicalFixture{}
	r, err := claimFixture(t, p)
	if err != nil {
		t.Fatal(err)
	}
	tab := &providerCodecBrowser{}
	routes := &pages{Browser: tab}
	s, err := lifecyclecap.New(ctx, scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		Browser:          routes,
		Results:          &exactResults{},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[s] = routes
	i := conversation.Input{
		Binding: binding(),
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
		},
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "fixture-account",
			ModelID:   "fixture-model",
			Effort:    "low",
		},
		Prompt: codecFixturePrompt,
	}
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareOn(s, ctx, 100)
	if err != nil || prepared == nil || prepared.Document.ProviderState != turn.ProviderHome || prepared.Document.ConversationID != "" {
		t.Fatal("new conversation did not prepare exact home", prepared, err)
	}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal("fixture Send precondition", err)
	}
	return r, p, s, tab, c, i
}

func codecRoundtrip(t *testing.T, r *Repo, p *physicalFixture) record {
	t.Helper()
	stored, err := decode(p.raw, r.owner.limits)
	if err != nil {
		t.Fatal("stored transition replay", err)
	}
	raw, err := encode(stored, r.owner.limits)
	if err != nil || !bytes.Equal(raw, p.raw) {
		t.Fatal("codec roundtrip changed metadata", err)
	}
	if bytes.Contains(raw, []byte(codecFixturePrompt)) || bytes.Contains(raw, []byte(codecFixtureAnswer)) {
		t.Fatal("transient content entered journal")
	}
	return stored
}

func completeCodecConversation(t *testing.T, c capabilityport.LiveConversation) {
	t.Helper()
	ctx := context.Background()
	// Accepted was already observed; delta, completion and quiescence follow.
	for n := 0; n < 3; n++ {
		if err := c.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	result, err := c.Result(ctx)
	if err != nil || result == nil || !result.Complete || result.ProviderConversationID != codecProviderCID || result.Text != codecFixtureAnswer {
		t.Fatal("bound result lost identity/content", result, err)
	}
	if err := acknowledgeOn(ctx, c, result.ResultID); err != nil {
		t.Fatal(err)
	}
}

func TestJournalReadsDeltaAfterAwaitingOwner(t *testing.T) {
	r, p, s, tab, c, _ := homeCodecOwner(t)
	tab.waitAfterAccept = true
	ctx := context.Background()
	for range 2 {
		if err := c.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	completeCodecConversation(t, c)
	want := r.owner.current.Writes
	proof, err := retired(s, ctx)
	if err != nil {
		t.Fatal(err)
	}
	next := journal.Scope{
		ProfileID:         scope.ProfileID,
		BackendGeneration: "next",
	}
	reader, err := successorFixture(p, proof, next, r.owner.limits)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	stored := reader.owner.predecessor.Writes
	if !reflect.DeepEqual(stored, want) || tab.sends != 1 {
		t.Fatal("successor read different writes or sent again", tab.sends)
	}
	for _, w := range stored {
		if w.Entry.Kind == journal.Delta && w.Entry.Before.Phase == turn.AwaitingOwner && w.Entry.After.LastSequence == 3 {
			return
		}
	}
	t.Fatal("missing combined delta from awaiting owner")
}

func TestHomeAcceptedJournalRoundtripAndBoundFollowup(t *testing.T) {
	r, p, s, tab, first, input := homeCodecOwner(t)
	ctx := context.Background()
	if err := first.Observe(ctx, 100); err != nil {
		t.Fatal("home Accepted publication", err)
	}
	stored := codecRoundtrip(t, r, p)
	accepted := stored.Writes[len(stored.Writes)-1].Entry
	expected := accepted.Before.Binding
	expected.Document.ProviderState, expected.Document.ConversationID = turn.ProviderBound, codecProviderCID
	if accepted.Kind != "accept" || accepted.Before.Binding.Document.ProviderState != turn.ProviderHome || accepted.Before.Binding.Document.ConversationID != "" || accepted.After.Binding != expected || !accepted.After.Accepted {
		t.Fatal("accept did not preserve exact physical binding while adopting CID")
	}
	completeCodecConversation(t, first)
	input.Binding.OperationID, input.Binding.TurnID = "follow-operation", "follow-turn"
	input.Binding.TurnGeneration++
	second, err := followOn(s, ctx, first, input)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareOn(s, ctx, 100)
	if err != nil || prepared == nil || prepared.Document.ProviderState != turn.ProviderBound || prepared.Document.ConversationID != codecProviderCID {
		t.Fatal("followup lost adopted CID", prepared, err)
	}
	if err := second.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := second.Observe(ctx, 100); err != nil {
		t.Fatal("already-bound followup Accepted", err)
	}
	stored = codecRoundtrip(t, r, p)
	follow := stored.Writes[len(stored.Writes)-1].Entry
	if follow.Kind != "accept" || follow.Before.Binding != follow.After.Binding || follow.After.Binding.Document.ConversationID != codecProviderCID {
		t.Fatal("bound acceptance changed provider identity")
	}
	changedFollow := stored
	changedFollow.Writes = append([]repoport.JournalWrite(nil), stored.Writes...)
	changedFollow.Writes[len(changedFollow.Writes)-1].Entry.After.Binding.Document.ConversationID = "other-provider-cid"
	assertInvalidProviderRecord(t, changedFollow, r.owner.limits)
	completeCodecConversation(t, second)
	proof, err := retired(s, ctx)
	if err != nil || proof == nil {
		t.Fatal("CPU retirement validation", err)
	}
	stored = codecRoundtrip(t, r, p)
	if stored.Retirement == nil || len(stored.Retirement.Turns) != 2 || tab.sends != 2 {
		t.Fatal("followup/retirement did not preserve both turns")
	}
	for _, retained := range stored.Retirement.Turns {
		if retained.Snapshot.Binding.Document.ProviderState != turn.ProviderBound || retained.Snapshot.Binding.Document.ConversationID != codecProviderCID || retained.Quiescence.Binding != retained.Snapshot.Binding || retained.AcknowledgedRevision == 0 || retained.ReleasedRevision == 0 {
			t.Fatal("decoded retirement lost original bound witnesses")
		}
	}
	// Decoding is validation only: no historical handle or restore admission.
	if _, err := r.OpenJournal(ctx, scope); err == nil {
		t.Fatal("decoded history reopened a retired owner")
	}
}

func TestHomeAcceptedCodecRejectsForgedBindingAndLifecycleChanges(t *testing.T) {
	r, p, _, _, c, _ := homeCodecOwner(t)
	if err := c.Observe(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	original := codecRoundtrip(t, r, p)
	cases := map[string]func(*repoport.JournalEntry){
		"view":                func(e *repoport.JournalEntry) { e.After.Binding.Document.ViewID = "other-view" },
		"view-generation":     func(e *repoport.JournalEntry) { e.After.Binding.Document.ViewGeneration++ },
		"document-generation": func(e *repoport.JournalEntry) { e.After.Binding.Document.DocumentGeneration++ },
		"slot":                func(e *repoport.JournalEntry) { e.After.Binding.Reservation.Ordinal++ },
		"slot-generation":     func(e *repoport.JournalEntry) { e.After.Binding.Reservation.Generation++ },
		"backend":             func(e *repoport.JournalEntry) { e.After.Binding.Reservation.BackendGeneration = "other-backend" },
		"turn":                func(e *repoport.JournalEntry) { e.After.Binding.Reservation.Identity.TurnID = "other-turn" },
		"turn-generation":     func(e *repoport.JournalEntry) { e.After.Binding.Reservation.Identity.Generation++ },
		"reservation":         func(e *repoport.JournalEntry) { e.After.Reservation.Generation++ },
		"logical-identity":    func(e *repoport.JournalEntry) { e.After.Identity.OperationID = "other-operation" },
		"missing-cid":         func(e *repoport.JournalEntry) { e.After.Binding.Document.ConversationID = "" },
		"malformed-cid":       func(e *repoport.JournalEntry) { e.After.Binding.Document.ConversationID = "invalid cid" },
		"still-home":          func(e *repoport.JournalEntry) { e.After.Binding.Document.ProviderState = turn.ProviderHome },
		"implicit-bound":      func(e *repoport.JournalEntry) { e.After.Binding.Document.ProviderState = "" },
		"unknown-state":       func(e *repoport.JournalEntry) { e.After.Binding.Document.ProviderState = "other" },
		"not-accepted":        func(e *repoport.JournalEntry) { e.After.Accepted = false },
		"not-dispatched":      func(e *repoport.JournalEntry) { e.After.SendIntent = false },
		"phase":               func(e *repoport.JournalEntry) { e.After.Phase = turn.Pending },
		"result":              func(e *repoport.JournalEntry) { e.After.HasResult = true },
		"old-document":        func(e *repoport.JournalEntry) { e.Before.Binding.Document.DocumentGeneration++ },
		"changed-authority":   func(e *repoport.JournalEntry) { e.Binding.TaskEpoch++ },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			changed := original
			changed.Writes = append([]repoport.JournalWrite(nil), original.Writes...)
			mutate(&changed.Writes[len(changed.Writes)-1].Entry)
			assertInvalidProviderRecord(t, changed, r.owner.limits)
		})
	}
	for _, cid := range []string{codecProviderCID, "second-provider-cid"} {
		t.Run("repeated-accept-"+cid, func(t *testing.T) {
			changed := original
			last := original.Writes[len(original.Writes)-1]
			last.PreviousRevision, last.Revision = last.Revision, last.Revision+1
			last.Entry.Before = last.Entry.After
			last.Entry.After.Binding.Document.ConversationID = cid
			changed.Writes = append(append([]repoport.JournalWrite(nil), original.Writes...), last)
			assertInvalidProviderRecord(t, changed, r.owner.limits)
		})
	}
	t.Run("accept-before-send", func(t *testing.T) {
		changed := original
		for n, w := range original.Writes {
			if w.Entry.Kind != "prepared" {
				continue
			}
			last := original.Writes[len(original.Writes)-1]
			last.PreviousRevision, last.Revision = w.Revision, w.Revision+1
			last.Entry.Before = w.Entry.After
			changed.Writes = append(append([]repoport.JournalWrite(nil), original.Writes[:n+1]...), last)
			assertInvalidProviderRecord(t, changed, r.owner.limits)
			return
		}
		t.Fatal("fixture has no prepared transition")
	})
	t.Run("post-accept-cid-change", func(t *testing.T) {
		if err := c.Observe(context.Background(), 100); err != nil {
			t.Fatal(err)
		}
		changed := codecRoundtrip(t, r, p)
		last := &changed.Writes[len(changed.Writes)-1].Entry
		if last.Kind != "delta" {
			t.Fatal("fixture has no bound delta")
		}
		last.Before.Binding.Document.ConversationID = "other-provider-cid"
		last.After.Binding.Document.ConversationID = "other-provider-cid"
		assertInvalidProviderRecord(t, changed, r.owner.limits)
	})
}

func assertInvalidProviderRecord(t *testing.T, changed record, limits Limits) {
	t.Helper()
	if _, err := encode(changed, limits); !errors.Is(err, Invalid) {
		t.Fatal("forged transition encoded", err)
	}
	// Marshal canonical-shaped hostile input directly, bypassing encode validation.
	raw, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decode(raw, limits); !errors.Is(err, Invalid) {
		t.Fatal("forged transition decoded", err)
	}
}

func TestHomeAcceptedLostJournalReplyRetainsCIDWithoutDuplicateSend(t *testing.T) {
	r, p, _, tab, c, _ := homeCodecOwner(t)
	p.replaceFault = true
	if err := c.Observe(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("lost journal reply became known acceptance", err)
	}
	published := codecRoundtrip(t, r, p)
	last := published.Writes[len(published.Writes)-1].Entry
	if last.Kind != "accept" || last.After.Binding.Document.ConversationID != codecProviderCID {
		t.Fatal("lost reply discarded published CID")
	}
	replaces := p.replaces
	if err := c.Send(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) || tab.sends != 1 || p.replaces != replaces {
		t.Fatal("unknown acceptance retried effect/publication", err)
	}
	if err := c.WithConversation(context.Background(), func(conversation.State) error {
		t.Fatal("unknown acceptance exposed known provider ownership")
		return nil
	}); !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("unknown acceptance lost fence", err)
	}
}

func readIntentCodecOwner(t *testing.T) (*Repo, *physicalFixture, *lifecyclecap.Capability, capabilityport.ReadTurn, conversation.Input) {
	t.Helper()
	p := &physicalFixture{}
	r, err := claimFixture(t, p)
	if err != nil {
		t.Fatal(err)
	}
	routes := &pages{Browser: &providerCodecBrowser{}}
	s, err := lifecyclecap.New(context.Background(), scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		Browser:          routes,
		Results:          &exactResults{},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[s] = routes
	i := conversation.Input{
		Binding: binding(),
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
		},
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "fixture-account",
			ModelID:   "fixture-model",
			Effort:    "low",
		},
		Prompt: codecFixturePrompt,
	}
	h, err := admitOn(s, context.Background(), i.Binding, digest)
	if err != nil {
		t.Fatal(err)
	}
	return r, p, s, h, i
}

func TestReadIntentCodecPromotionRoundtripAndOriginalAdmission(t *testing.T) {
	r, p, s, h, i := readIntentCodecOwner(t)
	ctx := context.Background()
	admitted := codecRoundtrip(t, r, p).Writes[0]
	c, err := promoteOn(s, ctx, h, i)
	if err != nil {
		t.Fatal(err)
	}
	stored := codecRoundtrip(t, r, p)
	if stored.Version != 3 || len(stored.Writes) != 2 || stored.Writes[0] != admitted || stored.Writes[1].Entry.Kind != "promote-conversation" || stored.Writes[1].Entry.IntentDigest == digest || stored.Writes[1].Entry.Binding != admitted.Entry.Binding || stored.Writes[1].Entry.Before.Phase != turn.Admitted || stored.Writes[1].Entry.After.Phase != turn.Pending {
		t.Fatal("promotion rewrote admission/storage version")
	}
	raw := append([]byte(nil), p.raw...)
	if duplicate, err := promoteOn(s, ctx, h, i); err != nil || duplicate != c || !bytes.Equal(p.raw, raw) {
		t.Fatal("duplicate wrote journal", err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	completeCodecConversation(t, c)
	codecRoundtrip(t, r, p)
}

func TestReadIntentCodecRejectsDuplicatePromotionAndChangedPhase(t *testing.T) {
	r, p, s, h, i := readIntentCodecOwner(t)
	if _, err := promoteOn(s, context.Background(), h, i); err != nil {
		t.Fatal(err)
	}
	stored := codecRoundtrip(t, r, p)
	for _, scenario := range []string{"duplicate", "duplicate changed digest", "pending before", "wrong after", "invalid digest", "missing digest", "closed", "effect", "foreign binding", "admission reinterpreted"} {
		t.Run(scenario, func(t *testing.T) {
			bad := stored
			bad.Writes = append([]repoport.JournalWrite(nil), stored.Writes...)
			e := &bad.Writes[1].Entry
			switch scenario {
			case "duplicate", "duplicate changed digest":
				duplicate := bad.Writes[1]
				duplicate.PreviousRevision, duplicate.Revision = 2, 3
				duplicate.Entry.Before = duplicate.Entry.After
				if scenario == "duplicate changed digest" {
					duplicate.Entry.IntentDigest = digest
				}
				bad.Writes = append(bad.Writes, duplicate)
			case "pending before":
				e.Before.Phase = turn.Pending
			case "wrong after":
				e.After.Phase = turn.Admitted
			case "invalid digest":
				e.IntentDigest = "not-a-digest"
			case "missing digest":
				e.IntentDigest = ""
			case "closed":
				e.Closed = true
			case "effect":
				e.Effect = "send"
			case "foreign binding":
				e.Binding.ParticipantID = "other"
			case "admission reinterpreted":
				e.Kind = "enqueue"
			}
			if _, err := encode(bad, r.owner.limits); err == nil {
				t.Fatal("invalid promotion record accepted")
			}
		})
	}
}

func TestReadIntentCodecWithdrawalAndOldRecordsKeepMeaning(t *testing.T) {
	r, p, s, h, _ := readIntentCodecOwner(t)
	admitted := codecRoundtrip(t, r, p)
	if err := withdrawOn(s, context.Background(), h); err != nil {
		t.Fatal(err)
	}
	stored := codecRoundtrip(t, r, p)
	if stored.Version != 3 || len(stored.Writes) != 3 || stored.Writes[0] != admitted.Writes[0] || stored.Writes[1].Entry.Kind != "cancel" || stored.Writes[2].Entry.Kind != "acknowledge" || !stored.Writes[2].Entry.After.DeliveryAcknowledged {
		t.Fatal("withdrawal changed codec contract")
	}
	raw := append([]byte(nil), p.raw...)
	if err := withdrawOn(s, context.Background(), h); err != nil || !bytes.Equal(raw, p.raw) {
		t.Fatal("withdrawal duplicate rewrote storage", err)
	}
	// The preexisting admission + enqueue representation still has no promotion
	// digest. Validation does not infer a conversation from this old record.
	old := admitted
	q, _ := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	before, _ := q.Admit(identity(binding()), digest)
	after, _ := q.Enqueue(identity(binding()))
	old.Writes = append(old.Writes, repoport.JournalWrite{
		Scope:            scope,
		PreviousRevision: 1,
		Revision:         2,
		Entry: repoport.JournalEntry{
			Binding: binding(),
			Kind:    "enqueue",
			Before:  before,
			After:   after,
		},
	})
	encoded, err := encode(old, r.owner.limits)
	if err != nil {
		t.Fatal("old record rejected", err)
	}
	decoded, err := decode(encoded, r.owner.limits)
	if err != nil || decoded.Writes[1].Entry.Kind != "enqueue" || decoded.Writes[1].Entry.IntentDigest != "" {
		t.Fatal("old enqueue reinterpreted", err)
	}
}

func TestResultPublicationCodecJoinsOnlyOriginalTerminalAndRetirement(t *testing.T) {
	r, p, s, _ := liveFixture(t, true)
	if _, err := retired(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	original, err := decode(p.raw, r.owner.limits)
	if err != nil {
		t.Fatal(err)
	}
	publication := journal.ResultPublication{
		Version: 1,
		Root:    fixtureRoot,
		StorageRoot: journal.Root{
			Device:   fixtureRoot.Device,
			Inode:    fixtureRoot.Inode + 1,
			OwnerUID: fixtureRoot.OwnerUID,
		},
		Digest:       [32]byte{7},
		EncodedBytes: 1024,
	}
	var terminal int
	for n, write := range original.Writes {
		if write.Entry.Kind == "finish" {
			terminal = n
		}
	}
	// This constructed codec vector is not live origin/retirement authority.
	original.Writes[terminal].Entry.ResultPublication = publication
	original.Retirement.Turns[0].ResultPublication = publication
	raw, err := encode(original, r.owner.limits)
	if err != nil {
		t.Fatal("closed reference rejected", err)
	}
	for name, mutate := range map[string]func(*record){
		"removed-terminal":   func(x *record) { x.Writes[terminal].Entry.ResultPublication = journal.ResultPublication{} },
		"removed-retirement": func(x *record) { x.Retirement.Turns[0].ResultPublication = journal.ResultPublication{} },
		"crossed-retirement": func(x *record) { x.Retirement.Turns[0].ResultPublication.Digest[0]++ },
		"wrong-root": func(x *record) {
			x.Writes[terminal].Entry.ResultPublication.Root.Inode++
			x.Retirement.Turns[0].ResultPublication = x.Writes[terminal].Entry.ResultPublication
		},
		"missing-storage-root": func(x *record) {
			x.Writes[terminal].Entry.ResultPublication.StorageRoot = journal.Root{}
			x.Retirement.Turns[0].ResultPublication = x.Writes[terminal].Entry.ResultPublication
		},
		"not-terminal": func(x *record) { x.Writes[0].Entry.ResultPublication = publication },
		"old-format":   func(x *record) { x.Version = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			changed, err := decode(raw, r.owner.limits)
			if err != nil {
				t.Fatal(err)
			}
			mutate(&changed)
			if _, err := encode(changed, r.owner.limits); err == nil {
				t.Fatal("unjoined publication accepted")
			}
		})
	}
}

func TestVersionTwoWithoutPublicationsKeepsCanonicalMeaning(t *testing.T) {
	r, p, _, _ := liveFixture(t, false)
	stored, err := decode(p.raw, r.owner.limits)
	if err != nil || stored.Version != 3 {
		t.Fatal(err)
	}
	stored.Version = 2
	raw, err := encode(stored, r.owner.limits)
	if err != nil {
		t.Fatal(err)
	}
	old, err := decode(raw, r.owner.limits)
	if err != nil || old.Version != 2 || len(old.Writes) != len(stored.Writes) {
		t.Fatal("legacy metadata was upgraded or reinterpreted", err)
	}
	for _, w := range old.Writes {
		if w.Entry.ResultPublication != (journal.ResultPublication{}) {
			t.Fatal("invented durable result")
		}
	}
}

// The journal as stored after one turn is admitted and queued: the record
// envelope and each write with its before and after snapshot. It holds digests
// and identities, never the prompt.
func TestQueuedJournalGoldenBytes(t *testing.T) {
	const want = `{"root":{"Device":11,"Inode":23,"OwnerUID":501},"incarnations":["backend"],"retirement":null,"version":3,"scope":{"ProfileID":"profile","BackendGeneration":"backend"},"writes":[{"Scope":{"ProfileID":"profile","BackendGeneration":"backend"},"PreviousRevision":0,"Revision":1,"Entry":{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":3},"Kind":"admit","Before":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Phase":"","Reserved":false,"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Bound":false,"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"SendIntent":false,"Accepted":false,"DeltaCount":0,"LastSequence":0,"OutstandingCallID":"","HasResult":false,"Result":{"ID":"","Outcome":"","Code":""},"DeliveryAcknowledged":false,"LifecycleSettled":false},"After":{"Identity":{"ProfileID":"profile","OwnerID":"owner","SessionID":"session","TaskID":"task","TurnID":"turn","OperationID":"operation","Generation":3},"Phase":"admitted","Reserved":false,"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Bound":false,"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"SendIntent":false,"Accepted":false,"DeltaCount":0,"LastSequence":0,"OutstandingCallID":"","HasResult":false,"Result":{"ID":"","Outcome":"","Code":""},"DeliveryAcknowledged":false,"LifecycleSettled":false},"IntentDigest":"0e5b84f5f8d05aa8638e2e2039ee4061eb6974bfbbd006b12bb88d01b0b1a1df","CallID":"","Effect":"","Closed":false,"Quiescence":{"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"ResultID":"","Sequence":0,"Confirmed":false},"Disposal":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"ResultID":"","Confirmed":false}}},{"Scope":{"ProfileID":"profile","BackendGeneration":"backend"},"PreviousRevision":1,"Revision":2,"Entry":{"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":7,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":3},"Kind":"enqueue","Before":{"Identity":{"ProfileID":"profile","OwnerID":"owner","SessionID":"session","TaskID":"task","TurnID":"turn","OperationID":"operation","Generation":3},"Phase":"admitted","Reserved":false,"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Bound":false,"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"SendIntent":false,"Accepted":false,"DeltaCount":0,"LastSequence":0,"OutstandingCallID":"","HasResult":false,"Result":{"ID":"","Outcome":"","Code":""},"DeliveryAcknowledged":false,"LifecycleSettled":false},"After":{"Identity":{"ProfileID":"profile","OwnerID":"owner","SessionID":"session","TaskID":"task","TurnID":"turn","OperationID":"operation","Generation":3},"Phase":"pending","Reserved":false,"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Bound":false,"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"SendIntent":false,"Accepted":false,"DeltaCount":0,"LastSequence":0,"OutstandingCallID":"","HasResult":false,"Result":{"ID":"","Outcome":"","Code":""},"DeliveryAcknowledged":false,"LifecycleSettled":false},"IntentDigest":"","CallID":"","Effect":"","Closed":false,"Quiescence":{"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"ResultID":"","Sequence":0,"Confirmed":false},"Disposal":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"ResultID":"","Confirmed":false}}}]}`
	ctx := context.Background()
	p := &physicalFixture{}
	r, err := claimFixture(t, p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := lifecyclecap.New(ctx, scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		Browser:          &providerCodecBrowser{},
		Results:          &exactResults{},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createOn(s, ctx, conversation.Input{
		Binding:  binding(),
		Required: selection.RequiredControls{Model: true},
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "a<b>&c\u2028ж",
			ModelID:   "fixture-model",
			Effort:    "low",
		},
		Prompt: codecFixturePrompt,
	}); err != nil {
		t.Fatal(err)
	}
	if string(p.raw) != want {
		t.Errorf("changed bytes: Journal %s", p.raw)
	}
	read, err := decode([]byte(want), r.owner.limits)
	if err != nil {
		t.Fatal("journal written today no longer reads", err)
	}
	if again, err := encode(read, r.owner.limits); err != nil || string(again) != want {
		t.Fatal("journal bytes changed on rewrite", err)
	}
}

// The list keeps an absent value absent and an empty one empty, omits a zero
// publication only, and refuses a field the stored write does not have.
func TestStoredWriteListShape(t *testing.T) {
	publication := journal.ResultPublication{
		Version: 1,
		Root: journal.Root{
			Device:   2,
			Inode:    3,
			OwnerUID: 4,
		},
		StorageRoot: journal.Root{
			Device:   5,
			Inode:    6,
			OwnerUID: 7,
		},
		Digest:       [32]byte{8},
		EncodedBytes: 9,
	}
	full := repoport.JournalWrite{
		Scope:            scope,
		PreviousRevision: 10,
		Revision:         11,
		Entry: repoport.JournalEntry{
			Binding:           binding(),
			Kind:              "kind",
			Before:            turn.Snapshot{LastSequence: 12},
			After:             turn.Snapshot{LastSequence: 13},
			IntentDigest:      "digest",
			CallID:            "call",
			Effect:            "effect",
			Closed:            true,
			Quiescence:        turn.QuiescenceEvidence{ResultID: "quiet"},
			Disposal:          turn.DisposalEvidence{ResultID: "disposed"},
			ResultPublication: publication,
		},
	}
	for name, list := range map[string]writeList{
		"absent":      nil,
		"empty":       {},
		"full":        {full},
		"unpublished": {{Scope: scope}},
	} {
		raw, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		if name == "absent" && string(raw) != "null" || name == "empty" && string(raw) != "[]" || bytes.Contains(raw, []byte(`"ResultPublication"`)) != (name == "full") {
			t.Fatalf("%s: changed bytes %s", name, raw)
		}
		var read writeList
		if err := json.Unmarshal(raw, &read); err != nil || !reflect.DeepEqual(read, list) {
			t.Fatalf("%s: read %+v %v", name, read, err)
		}
	}
	raw, _ := json.Marshal(writeList{full})
	for name, changed := range map[string][]byte{
		"write": bytes.Replace(raw, []byte(`{"Scope"`), []byte(`{"Other":1,"Scope"`), 1),
		"entry": bytes.Replace(raw, []byte(`"Kind":"kind"`), []byte(`"Kind":"kind","Other":1`), 1),
	} {
		var read writeList
		if bytes.Equal(changed, raw) || json.Unmarshal(changed, &read) == nil {
			t.Errorf("%s: unknown field accepted", name)
		}
	}
}

// An absent list stays apart from an empty one, and what is not a list of known
// writes is refused.
func TestWriteListDecodesOneWriteAtATime(t *testing.T) {
	var list writeList
	if err := json.Unmarshal([]byte("null"), &list); err != nil || list != nil {
		t.Fatal("absent", list, err)
	}
	if err := json.Unmarshal([]byte("[]"), &list); err != nil || list == nil || len(list) != 0 {
		t.Fatal("empty", list, err)
	}
	if err := json.Unmarshal([]byte(`[{"Revision":1},{"Revision":2}]`), &list); err != nil || len(list) != 2 || list[0].Revision != 1 || list[1].Revision != 2 {
		t.Fatal("two writes", list, err)
	}
	for _, raw := range []string{`{}`, `1`, `[1]`, `[{"Unknown":1}]`, `[{"Entry":{"Unknown":1}}]`} {
		if err := json.Unmarshal([]byte(raw), &list); err == nil {
			t.Fatal("accepted", raw)
		}
	}
}

type unsentCodecBrowser struct {
	providerCodecBrowser
	unsent bool
}

func (b *unsentCodecBrowser) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	if b.unsent {
		return nil, clientport.ErrNotHandedOut
	}
	return b.providerCodecBrowser.Prepare(r)
}

// The turn that no browser was given is stored as one cancelled in the queue,
// which the releases before this one read, and the turns after it replay.
func TestAPreparationThatWasNotHandedOutLeavesNoIntent(t *testing.T) {
	ctx := context.Background()
	p := &physicalFixture{}
	r, err := claimFixture(t, p)
	if err != nil {
		t.Fatal(err)
	}
	tab := &unsentCodecBrowser{unsent: true}
	routes := &pages{Browser: tab}
	s, err := lifecyclecap.New(ctx, scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		Browser:          routes,
		Results:          &exactResults{},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	pagesOf[s] = routes
	input := conversation.Input{
		Binding: binding(),
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
		},
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "fixture-account",
			ModelID:   "fixture-model",
			Effort:    "low",
		},
		Prompt: codecFixturePrompt,
	}
	if _, err := createOn(s, ctx, input); err != nil {
		t.Fatal(err)
	}
	if out, err := s.PrepareNext(ctx, 100); !errors.Is(err, domain.ErrLifecycleUnavailable) || out == nil {
		t.Fatal(out, err)
	}
	stored := codecRoundtrip(t, r, p)
	kinds := []string{}
	for _, w := range stored.Writes {
		kinds = append(kinds, string(w.Entry.Kind))
	}
	if !reflect.DeepEqual(kinds, []string{"admit", "enqueue", "cancel"}) {
		t.Fatal(kinds)
	}
	tab.unsent = false
	input.Binding.TaskID, input.Binding.TurnID, input.Binding.OperationID = "task-after", "turn-after", "operation-after"
	c, err := createOn(s, ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	codecRoundtrip(t, r, p)
}

// Only the pending preparation of the same turn gives way, and only to its cancel.
func TestNoOtherWriteTakesTheLastOnesPlace(t *testing.T) {
	before := turn.Snapshot{Phase: turn.Pending}
	reserve := repoport.JournalWrite{
		PreviousRevision: 2,
		Revision:         3,
		Entry: repoport.JournalEntry{
			Binding: binding(),
			Kind:    "reserve",
			Effect:  "prepare",
			Before:  before,
		},
	}
	cancel := repoport.JournalWrite{
		PreviousRevision: 2,
		Revision:         3,
		Entry: repoport.JournalEntry{
			Binding: binding(),
			Kind:    "cancel",
			Before:  before,
		},
	}
	if !undoes([]repoport.JournalWrite{reserve}, cancel) || undoes(nil, cancel) {
		t.Fatal("the preparation does not give way")
	}
	for name, change := range map[string]func(last, w *repoport.JournalWrite){
		"a send":        func(last, _ *repoport.JournalWrite) { last.Entry.Kind, last.Entry.Effect = "dispatch", "send" },
		"no intent":     func(last, _ *repoport.JournalWrite) { last.Entry.Effect = "" },
		"another kind":  func(_, w *repoport.JournalWrite) { w.Entry.Kind = "prepared" },
		"another turn":  func(_, w *repoport.JournalWrite) { w.Entry.Binding.TurnID = "other" },
		"another state": func(_, w *repoport.JournalWrite) { w.Entry.Before.Reserved = true },
		"the next one":  func(_, w *repoport.JournalWrite) { w.PreviousRevision, w.Revision = 3, 4 },
	} {
		last, w := reserve, cancel
		change(&last, &w)
		if undoes([]repoport.JournalWrite{last}, w) {
			t.Error(name)
		}
	}
}

// unknownSendRecord is a journal of one turn whose Send has an unknown outcome:
// six writes.
func unknownSendRecord(t *testing.T) record {
	t.Helper()
	value := emptyRecord()
	q, _ := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	b := binding()
	appendWrite := func(kind string, before, after turn.Snapshot, effect, intent string) {
		n := uint64(len(value.Writes))
		value.Writes = append(value.Writes, repoport.JournalWrite{
			Scope:            scope,
			PreviousRevision: n,
			Revision:         n + 1,
			Entry: repoport.JournalEntry{
				Binding:      b,
				Kind:         journal.Kind(kind),
				Before:       before,
				After:        after,
				Effect:       effect,
				IntentDigest: intent,
				Closed:       after.HasResult,
			},
		})
	}
	after, err := q.Admit(identity(b), digest)
	if err != nil {
		t.Fatal(err)
	}
	appendWrite("admit", turn.Snapshot{}, after, "", digest)
	before := after
	after, err = q.Enqueue(identity(b))
	if err != nil {
		t.Fatal(err)
	}
	appendWrite("enqueue", before, after, "", "")
	before = after
	r, err := q.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	after, _ = q.Snapshot(identity(b))
	appendWrite("reserve", before, after, "prepare", "")
	before = after
	after, err = q.Bind(r, turn.Document{
		ProviderState:      turn.ProviderHome,
		ViewID:             "fixture-view",
		ViewGeneration:     1,
		DocumentGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	appendWrite("prepared", before, after, "", "")
	before = after
	after, err = q.Dispatch(after.Binding)
	if err != nil {
		t.Fatal(err)
	}
	appendWrite("dispatch", before, after, "send", "")
	before = after
	after, err = q.Finish(after.Binding, turn.Result{
		ID:      "fixture-unknown-result",
		Outcome: turn.UnknownOutcome,
		Code:    "SEND_OUTCOME_UNKNOWN",
	})
	if err != nil {
		t.Fatal(err)
	}
	appendWrite("send-settled", before, after, "", "")
	return value
}

func emptyRecord() record {
	return record{
		Version:      3,
		Root:         fixtureRoot,
		Scope:        scope,
		Incarnations: []string{scope.BackendGeneration},
		Writes:       []repoport.JournalWrite{},
	}
}

func TestDecodeRejectsNoncanonicalScopeAndOverflow(t *testing.T) {
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 256,
	}
	encoded := func(value record) []byte {
		t.Helper()
		raw, err := encode(value, limits)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	refused := func(name string, raw []byte, limits Limits) {
		t.Helper()
		if _, err := decode(raw, limits); err == nil || strings.Contains(err.Error(), "fixture-private") {
			t.Fatal(name, err)
		}
	}
	raw := encoded(emptyRecord())
	if _, err := decode(raw, Limits{
		Bytes:   len(raw),
		Records: 1,
	}); err != nil {
		t.Fatal("exact accepted byte/incarnation budget refused", err)
	}
	for _, bad := range [][]byte{
		nil, append(append([]byte(nil), raw...), ' '), append(append([]byte(nil), raw...), []byte(" {}")...),
		[]byte(strings.Replace(string(raw), `"version":3`, `"version":3,"version":3`, 1)),
		[]byte(strings.Replace(string(raw), `"version":3`, `"version":3,"Prompt":"fixture-private"`, 1)),
		[]byte(strings.Replace(string(raw), `"writes":[]`, `"writes":null`, 1)),
		[]byte(strings.Replace(string(raw), `"version":3`, `"version":3.0`, 1)),
		[]byte(strings.Replace(string(raw), `"incarnations":["backend"]`, `"incarnations":["backend","backend"]`, 1)),
	} {
		refused("noncanonical", bad, limits)
	}
	refused("byte overflow", raw, Limits{
		Bytes:   len(raw) - 1,
		Records: 256,
	})
	value := emptyRecord()
	value.Incarnations = []string{"old", scope.BackendGeneration}
	raw = encoded(value)
	refused("incarnation overflow", raw, Limits{
		Bytes:   len(raw),
		Records: 1,
	})
	value = unknownSendRecord(t)
	raw = encoded(value)
	refused("write overflow", raw, Limits{
		Bytes:   len(raw),
		Records: len(value.Writes) - 1,
	})
	value.Writes[0].Scope.BackendGeneration = "crossed-backend"
	raw, _ = json.Marshal(value)
	refused("crossed write scope", raw, limits)
	r, p, owner, _ := liveFixture(t, false)
	if _, err := retired(owner, context.Background()); err != nil {
		t.Fatal(err)
	}
	stored, err := decode(p.raw, r.owner.limits)
	if err != nil {
		t.Fatal(err)
	}
	refused("retirement record overflow", p.raw, Limits{
		Bytes:   len(p.raw),
		Records: len(stored.Writes),
	})
	value = emptyRecord()
	value.Retirement = &retirementrepo.Write{
		Scope:    scope,
		Root:     fixtureRoot,
		Revision: 2,
		Turns:    []journal.RetirementTurn{},
	}
	// Bypass the encoder to challenge the decoder's semantic checks.
	raw, _ = json.Marshal(value)
	refused("invalid recorded retirement", raw, limits)
}
