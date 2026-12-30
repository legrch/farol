package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// journalOpenings records what the handoff owner asked the journal to do.
type journalOpenings struct {
	creates, succeeds int
	scope             journal.Scope
	proof             repo.CleanRetirement
	fail              error
}

func (j *journalOpenings) Create(context.Context) error {
	j.creates++
	return j.fail
}

func (j *journalOpenings) Succeed(_ context.Context, scope journal.Scope, proof repo.CleanRetirement) error {
	j.succeeds++
	j.scope, j.proof = scope, proof
	return j.fail
}

// loadStore answers Load with a fixed head and error.
type loadStore struct {
	*memoryStore
	answer *domainhandoff.Head
	err    error
}

func (s loadStore) Load(context.Context) (*domainhandoff.Head, error) { return s.answer, s.err }

func openCommand(mode domainhandoff.StoreMode) OpenCommand {
	return OpenCommand{Mode: mode, Binding: consumption().NextBinding, PreviousHostDrainConfirmed: true}
}

func opening(s *Service, journal *journalOpenings, attempts *int) Opening {
	return OpenWith(s, journal, func() (string, error) {
		*attempts++
		return consumption().AttemptID, nil
	})
}

func TestOpenCreatesOnlyOverANeverUsedHandoff(t *testing.T) {
	journal, attempts := &journalOpenings{}, 0
	m := &memoryStore{}
	s, _ := New(m)
	out, err := opening(s, journal, &attempts).Open(context.Background(), openCommand(domainhandoff.StoreCreate))
	if err != nil || out.History != nil || journal.creates != 1 || journal.succeeds != 0 || attempts != 0 || m.calls != 0 {
		t.Fatal("first provisioning", out, err, journal.creates, journal.succeeds, attempts, m.calls)
	}
	lost := errors.New("journal refused")
	journal = &journalOpenings{fail: lost}
	if out, err = opening(s, journal, &attempts).Open(context.Background(), openCommand(domainhandoff.StoreCreate)); out != nil || err != lost || journal.creates != 1 || journal.succeeds != 0 {
		t.Fatal("failed creation", out, err, journal.creates, journal.succeeds)
	}

	s, m, _ = terminated(t)
	journal = &journalOpenings{}
	calls := m.calls
	if out, err = opening(s, journal, &attempts).Open(context.Background(), openCommand(domainhandoff.StoreCreate)); out != nil || err != Refused || journal.creates != 0 || m.calls != calls {
		t.Fatal("recorded handoff created over", out, err, journal.creates)
	}
}

func TestOpenReportsTheStoreAnswerWithoutTouchingTheJournal(t *testing.T) {
	lost := errors.New("handoff load lost")
	for _, mode := range []domainhandoff.StoreMode{domainhandoff.StoreCreate, domainhandoff.StoreOpen} {
		for name, c := range map[string]struct {
			store loadStore
			want  error
		}{
			"error":    {loadStore{memoryStore: &memoryStore{}, err: lost}, lost},
			"nil-head": {loadStore{memoryStore: &memoryStore{}}, Refused},
		} {
			journal, attempts := &journalOpenings{}, 0
			s, _ := New(c.store)
			out, err := opening(s, journal, &attempts).Open(context.Background(), openCommand(mode))
			if out != nil || err != c.want || journal.creates+journal.succeeds+attempts != 0 || c.store.fenced {
				t.Fatal(mode, name, out, err)
			}
		}
	}
}

func TestOpenRefusesAnUnlistedModeAndANeverUsedSuccessor(t *testing.T) {
	journal, attempts := &journalOpenings{}, 0
	m := &memoryStore{}
	s, _ := New(m)
	for _, mode := range []domainhandoff.StoreMode{"", "recover", domainhandoff.StoreOpen} {
		out, err := opening(s, journal, &attempts).Open(context.Background(), openCommand(mode))
		if out != nil || err != Refused {
			t.Fatal(mode, out, err)
		}
	}
	if journal.creates+journal.succeeds+attempts+m.calls != 0 {
		t.Fatal("a refused opening acted", journal.creates, journal.succeeds, attempts, m.calls)
	}
}

func TestOpenConsumesTheTerminatedHandoffBeforeTheJournal(t *testing.T) {
	s, m, _ := terminated(t)
	journal, attempts := &journalOpenings{}, 0
	calls := m.calls
	undrained := openCommand(domainhandoff.StoreOpen)
	undrained.PreviousHostDrainConfirmed = false
	if out, err := opening(s, journal, &attempts).Open(context.Background(), undrained); out != nil || err != Refused || attempts != 0 {
		t.Fatal("undrained successor", out, err, attempts)
	}
	same := openCommand(domainhandoff.StoreOpen)
	same.Binding.BackendGeneration = binding().BackendGeneration
	if out, err := opening(s, journal, &attempts).Open(context.Background(), same); out != nil || err == nil {
		t.Fatal("same generation", out, err)
	}
	lost := errors.New("no entropy")
	blind := OpenWith(s, journal, func() (string, error) { return "", lost })
	if out, err := blind.Open(context.Background(), openCommand(domainhandoff.StoreOpen)); out != nil || err != lost {
		t.Fatal("attempt identity", out, err)
	}
	if journal.creates+journal.succeeds != 0 || m.calls != calls {
		t.Fatal("a refused successor wrote", journal.creates, journal.succeeds, m.calls)
	}

	out, err := opening(s, journal, &attempts).Open(context.Background(), openCommand(domainhandoff.StoreOpen))
	if err != nil || journal.succeeds != 1 || journal.creates != 0 || journal.scope != consumption().Next || journal.proof == nil {
		t.Fatal("successor", out, err, journal.succeeds)
	}
	record := m.head.Record
	if record.Stage != handoff.Consumed || *record.Consumption != consumption() || out.History == nil || out.History.anchor.HeadDigest != m.head.Digest {
		t.Fatal("consumption or history lost", record.Stage, out.History)
	}
}

func TestOpenNeverRetriesAFailedConsumptionOrJournal(t *testing.T) {
	t.Run("publication", func(t *testing.T) {
		s, m, _ := terminated(t)
		m.fault = "error"
		journal, attempts := &journalOpenings{}, 0
		if out, err := opening(s, journal, &attempts).Open(context.Background(), openCommand(domainhandoff.StoreOpen)); out != nil || err != Unknown {
			t.Fatal("lost consumption", out, err)
		}
		if journal.succeeds != 0 || !m.fenced {
			t.Fatal("journal opened over an unknown consumption")
		}
	})
	t.Run("journal", func(t *testing.T) {
		s, m, _ := terminated(t)
		lost := errors.New("journal unknown")
		journal, attempts := &journalOpenings{fail: lost}, 0
		if out, err := opening(s, journal, &attempts).Open(context.Background(), openCommand(domainhandoff.StoreOpen)); out != nil || err != lost {
			t.Fatal("journal failure", out, err)
		}
		calls := m.calls
		if out, err := opening(s, journal, &attempts).Open(context.Background(), openCommand(domainhandoff.StoreOpen)); out != nil || err != Refused {
			t.Fatal("consumed handoff reopened", out, err)
		}
		if journal.succeeds != 1 || m.calls != calls {
			t.Fatal("journal or consumption repeated", journal.succeeds, m.calls)
		}
	})
}

func TestOpenJournalSelectsOneWayForTheStart(t *testing.T) {
	lost := errors.New("opening refused")
	for name, c := range map[string]struct {
		fresh           bool
		lifetime        string
		strict, handoff int
	}{
		"handoff":       {lifetime: "host-1", handoff: 1},
		"fresh":         {fresh: true, lifetime: "host-1", strict: 1},
		"fresh-unnamed": {fresh: true, strict: 1},
		"legacy":        {strict: 1},
	} {
		for _, fail := range []error{nil, lost} {
			strict, handoff := 0, 0
			err := OpenJournal(context.Background(), c.fresh, c.lifetime,
				func(context.Context) error { strict++; return fail },
				func(context.Context) error { handoff++; return fail })
			if err != fail || strict != c.strict || handoff != c.handoff {
				t.Fatal(name, fail, err, strict, handoff)
			}
		}
	}
}
