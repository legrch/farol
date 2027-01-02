package lifecycle

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// These use the actual Chat owner/adapter with CPU storage fixtures only. The
// fixture lease models serialization but proves no native flock/rename/fsync.
func liveFixture(t *testing.T, bound bool) (*Repo, *physicalFixture, *lifecyclecap.Capability, capabilityport.ReadTurn) {
	t.Helper()
	ctx := context.Background()
	if bound {
		// Promotion keeps the original admission's handle for the reader.
		r, p, s, h, i := readIntentCodecOwner(t)
		c, err := promoteOn(s, ctx, h, i)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := prepareOn(s, ctx, 100); err != nil {
			t.Fatal(err)
		}
		if err := c.Send(ctx, 100); err != nil {
			t.Fatal(err)
		}
		if err := c.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
		completeCodecConversation(t, c)
		// A repeated acknowledgement keeps the first revision in the proof.
		if err := acknowledgeOn(ctx, c, i.Binding.OperationID); err != nil {
			t.Fatal(err)
		}
		return r, p, s, h
	}
	p := &physicalFixture{}
	r, err := claimFixture(t, p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := lifecyclecap.New(ctx, scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := admitOn(s, ctx, binding(), digest)
	if err != nil {
		t.Fatal(err)
	}
	if err := withdrawOn(s, ctx, h); err != nil {
		t.Fatal(err)
	}
	return r, p, s, h
}

func successorFixture(p *physicalFixture, origin repoport.CleanRetirement, next journal.Scope, limits Limits) (*Repo, error) {
	proof, err := captureProof(context.Background(), origin)
	if err != nil || p.leased {
		return nil, failure(Refused, false)
	}
	p.leased = true
	r := newOwner("profile", limits, &fixtureStorage{root: p}, fixtureRoot)
	if err := qualifySuccessor(context.Background(), r, next, proof); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func TestActualKnownCleanRetirementAdmitsOnlyEmptySuccessor(t *testing.T) {
	r, p, s, old := liveFixture(t, true)
	proof, err := retired(s, context.Background())
	if err != nil || proof == nil {
		t.Fatal(proof, err)
	}
	known, err := captureProof(context.Background(), proof)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := decode(p.raw, r.owner.limits)
	if err != nil || stored.Retirement == nil || !journal.SameRetirement(journal.RetirementWrite(*stored.Retirement), known.Write) {
		t.Fatal("retirement publication mismatch", err)
	}
	e := known.Write.Turns[0].Quiescence
	if e.Sequence != 4 || e.Binding.Document.ViewID != "fixture-view" || p.closes != 1 || p.leased || !p.claim {
		t.Fatal("cleanup proof or permanent fence lost")
	}
	if strings.Contains(string(p.raw), codecFixturePrompt) || strings.Contains(string(p.raw), codecFixtureAnswer) {
		t.Fatal("private body persisted")
	}
	if err := old.WithCurrent(context.Background(), func(value *capabilityport.CurrentTurn) error {
		if value != nil {
			t.Fatal("historical positive current")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Ordinary construction never infers retirement from these bytes.
	if _, err := claimFixture(t, p); !errors.Is(err, Refused) {
		t.Fatal("generic reopen inferred authority", err)
	}
	next := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "next",
	}
	newRepo, err := successorFixture(p, proof, next, r.owner.limits)
	if err != nil {
		t.Fatal(err)
	}
	newOwner, err := lifecyclecap.New(context.Background(), next, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          newRepo,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	freshRecord, err := decode(p.raw, r.owner.limits)
	if err != nil || freshRecord.Retirement != nil || len(freshRecord.Writes) != 0 || len(freshRecord.Incarnations) != 2 {
		t.Fatal("history restored as live state", freshRecord, err)
	}
	if _, err := admitOn(newOwner, context.Background(), binding(), digest); !errors.Is(err, domain.LifecycleCode("CHAT_LIFECYCLE_MISMATCH")) {
		t.Fatal("old incarnation admitted", err)
	}
	b := binding()
	b.BackendGeneration = "next"
	b.OperationID = "new-operation"
	b.TurnID = "new-turn"
	b.TurnGeneration++
	current, err := admitOn(newOwner, context.Background(), b, digest)
	if err != nil || current == nil {
		t.Fatal(current, err)
	}
	if err := current.WithCurrent(context.Background(), func(value *capabilityport.CurrentTurn) error {
		if value == nil || value.Binding != b {
			t.Fatal("missing new live admission")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := successorFixture(p, proof, journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "third",
	}, r.owner.limits); !errors.Is(err, Refused) {
		t.Fatal("proof reused concurrently", err)
	}
	if err := newRepo.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := successorFixture(p, proof, journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "third",
	}, r.owner.limits); !errors.Is(err, Refused) {
		t.Fatal("consumed publication proof reused", err)
	}
}

func TestRetirementPublicationLostReplyCancellationOrCloseUnknownStayFenced(t *testing.T) {
	for _, fault := range []string{"reply", "cancel", "close"} {
		t.Run(fault, func(t *testing.T) {
			r, p, s, h := liveFixture(t, false)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "reply":
				p.replaceFault = true
			case "cancel":
				p.hook = cancel
			case "close":
				p.closeFault = true
			}
			if proof, err := retired(s, ctx); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal("unknown retirement minted proof", proof, err)
			}
			stored, err := decode(p.raw, r.owner.limits)
			if err != nil || stored.Retirement == nil {
				t.Fatal("uncertain publication discarded", err)
			}
			replaces := p.replaces
			if _, err := r.RetireJournal(context.Background(), journal.RetirementWrite(*stored.Retirement)); !errors.Is(err, Unknown) || p.replaces != replaces {
				t.Fatal("retirement replay", err)
			}
			if _, err := retired(s, context.Background()); !errors.Is(err, domain.ErrLifecycleUnsettled) || p.replaces != replaces {
				t.Fatal("owner retry", err)
			}
			if _, err := claimFixture(t, p); !errors.Is(err, Refused) {
				t.Fatal("unknown root bypassed", err)
			}
			if err := h.WithCurrent(context.Background(), func(value *capabilityport.CurrentTurn) error {
				if value == nil || value.Persistence != capabilityport.UnknownCommit {
					t.Fatal("unknown became absent/current")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRetirementCodecRequiresOriginalCommittedWitnessesAndCompleteRegistry(t *testing.T) {
	r, p, s, _ := liveFixture(t, true)
	if _, err := retired(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	before, tail, found := strings.Cut(string(p.raw), `,"SettledRevision":`)
	_, after, more := strings.Cut(tail, ",")
	if !found || !more {
		t.Fatal("missing turn in the journal fixture")
	}
	for _, replacement := range []string{"", `,"UnknownRevision":0`} {
		changed := before + replacement + "," + after
		if _, err := decode([]byte(changed), r.owner.limits); err == nil {
			t.Fatal("accepted a missing or unknown turn field")
		}
	}
	for _, mutate := range []func(*record){
		func(v *record) { v.Retirement.Turns = nil },
		func(v *record) { v.Retirement.Turns = []journal.RetirementTurn{} },
		func(v *record) { v.Retirement.PreviousRevision++ },
		func(v *record) { v.Retirement.Root.Inode++ },
		func(v *record) { v.Retirement.Scope.BackendGeneration = "crossed" },
		func(v *record) { v.Retirement.Turns[0].AcknowledgedRevision = 0 },
		func(v *record) { v.Retirement.Turns[0].ReleasedRevision = 0 },
		func(v *record) { v.Retirement.Turns[0].Quiescence.Sequence = 2 },
		func(v *record) { v.Retirement.Turns[0].Quiescence.Binding.Document.DocumentGeneration++ },
		func(v *record) { v.Retirement.Turns[0].Quiescence.Confirmed = false },
		func(v *record) {
			for n := range v.Writes {
				if v.Writes[n].Entry.Kind == "settle" {
					v.Writes[n].Entry.Quiescence = turn.QuiescenceEvidence{}
				}
			}
		},
		func(v *record) { v.Version = 1 },
		func(v *record) { v.Incarnations = []string{scope.BackendGeneration, scope.BackendGeneration} },
	} {
		value, err := decode(p.raw, r.owner.limits)
		if err != nil {
			t.Fatal(err)
		}
		mutate(&value)
		if _, err := encode(value, r.owner.limits); err == nil {
			t.Fatal("invented or missing clean evidence accepted")
		}
	}
}

func TestFreshSuccessorLostReplyCannotUseOldRetirementProofAgain(t *testing.T) {
	r, p, s, _ := liveFixture(t, false)
	proof, err := retired(s, context.Background())
	if err != nil {
		t.Fatal(err)
	}
	next := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "next",
	}
	newRepo, err := successorFixture(p, proof, next, r.owner.limits)
	if err != nil {
		t.Fatal(err)
	}
	p.replaceFault = true
	if newOwner, err := lifecyclecap.New(context.Background(), next, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          newRepo,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	}); newOwner != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
		t.Fatal("uncertain empty publication became live", newOwner, err)
	}
	if err := newRepo.Close(); err != nil {
		t.Fatal(err)
	}
	stored, err := decode(p.raw, r.owner.limits)
	if err != nil || stored.Scope != next || stored.Retirement != nil || len(stored.Writes) != 0 {
		t.Fatal("fresh unknown fence discarded", err)
	}
	p.replaceFault = false
	if _, err := successorFixture(p, proof, journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "third",
	}, r.owner.limits); !errors.Is(err, Refused) {
		t.Fatal("fresh scope cleared unknown publication", err)
	}
}

func TestExactRootPublicationAndIncarnationTombstonesRemainRequired(t *testing.T) {
	for _, mismatch := range []string{"root", "digest", "scope", "same-incarnation"} {
		t.Run(mismatch, func(t *testing.T) {
			r, p, s, _ := liveFixture(t, false)
			proof, err := retired(s, context.Background())
			if err != nil {
				t.Fatal(err)
			}
			known, err := captureProof(context.Background(), proof)
			if err != nil {
				t.Fatal(err)
			}
			next := journal.Scope{
				ProfileID:         "profile",
				BackendGeneration: "next",
			}
			switch mismatch {
			case "root":
				known.Write.Root.Inode++
			case "digest":
				known.PublicationDigest[0]++
			case "scope":
				next.ProfileID = "other"
			case "same-incarnation":
				next = scope
			}
			fixture := newOwner("profile", r.owner.limits, &fixtureStorage{root: p}, fixtureRoot)
			before := p.replaces
			if err := qualifySuccessor(context.Background(), fixture, next, known); !errors.Is(err, Refused) || p.replaces != before {
				t.Fatal("mismatched proof accepted", err)
			}
		})
	}
	limits := Limits{
		Bytes:   1024 * 1024,
		Records: 3,
	}
	p := &physicalFixture{
		claim:  true,
		leased: true,
	}
	r := newOwner("profile", limits, &fixtureStorage{root: p}, fixtureRoot)
	s, err := lifecyclecap.New(context.Background(), scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          r,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, generation := range []string{"second", "third"} {
		proof, err := retired(s, context.Background())
		if err != nil {
			t.Fatal(err)
		}
		next := journal.Scope{
			ProfileID:         "profile",
			BackendGeneration: generation,
		}
		r, err = successorFixture(p, proof, next, limits)
		if err != nil {
			t.Fatal(err)
		}
		s, err = lifecyclecap.New(context.Background(), next, lifecyclecap.Deps{
			Gate:             &sync.Mutex{},
			Journal:          r,
			ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	proof, err := retired(s, context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := successorFixture(p, proof, journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "fourth",
	}, limits); !errors.Is(err, Refused) {
		t.Fatal("tombstones evicted", err)
	}
	stored, err := decode(p.raw, limits)
	if err != nil || len(stored.Incarnations) != 3 {
		t.Fatal("saturated evidence discarded", err)
	}
}

type invalidOrigin struct {
	mode string
}

func (p invalidOrigin) WithRetirement(ctx context.Context, inspect func(*journal.RetirementReceipt) error) error {
	switch p.mode {
	case "unknown":
		return Unknown
	case "nil":
		return inspect(nil)
	case "twice":
		inspect(nil)
		return inspect(nil)
	}
	return nil
}

func TestCheapReopenOriginValidationNeverCallsNativeIO(t *testing.T) {
	next := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "next",
	}
	root := Root{
		Path:      "deliberately invalid",
		ProfileID: "profile",
		Device:    11,
		Inode:     23,
		OwnerUID:  501,
	}
	for _, proof := range []repoport.CleanRetirement{nil, invalidOrigin{"unknown"}, invalidOrigin{"nil"}, invalidOrigin{"twice"}, invalidOrigin{"no-callback"}} {
		if r, err := NewAfterRetirement(context.Background(), root, next, Limits{
			Bytes:   1024,
			Records: 3,
		}, proof); r != nil || err == nil {
			t.Fatal("invalid origin reached native constructor", r, err)
		}
	}
}

func TestCodecCannotRetireComputerCallErasedByTerminalProjection(t *testing.T) {
	r, p := storedCall(t, true)
	stored, err := decode(p.raw, r.owner.limits)
	if err != nil {
		t.Fatal(err)
	}
	retiring := journal.RetirementTurn{Binding: binding()}
	for _, w := range stored.Writes {
		retiring.Snapshot = w.Entry.After
		switch w.Entry.Kind {
		case "finish":
			retiring.ResultPublication = w.Entry.ResultPublication
		case "acknowledge":
			retiring.AcknowledgedRevision = w.Revision
		case "settle":
			retiring.SettledRevision, retiring.Quiescence = w.Revision, w.Entry.Quiescence
		case "release":
			retiring.ReleasedRevision = w.Revision
		}
	}
	if retiring.Snapshot.OutstandingCallID != "" || !retiring.Snapshot.LifecycleSettled {
		t.Fatal("fixture does not exhibit erased projection")
	}
	before := p.replaces
	w := journal.RetirementWrite{
		Scope:            scope,
		Root:             fixtureRoot,
		PreviousRevision: uint64(len(stored.Writes)),
		Revision:         uint64(len(stored.Writes)) + 1,
		Turns:            []journal.RetirementTurn{retiring},
	}
	if receipt, err := r.RetireJournal(context.Background(), w); receipt != nil || !errors.Is(err, Refused) || p.replaces != before {
		t.Fatal("codec forgot unresolved call", receipt, err)
	}
}

// retired returns the original proof only on success.
func retired(s *lifecyclecap.Capability, ctx context.Context) (repoport.CleanRetirement, error) {
	out, err := s.Retire(ctx)
	if (out == nil) == (err == nil) {
		panic("retirement result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}
