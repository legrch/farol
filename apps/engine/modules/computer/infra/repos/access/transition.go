package access

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

// transitionRestricted reports whether a pending Stop or a stored transition
// restricts current authority. Only an earlier version wrote a transition, and
// nothing can lift the restriction of an unresolved or committed one any more.
func (s *Repo) transitionRestricted() bool {
	// The separately owned ORIGINAL Stop must fence current authority even
	// without any stored transition.
	if s.stopPresent && s.stops.Pending() {
		return true
	}
	if !s.journalPresent {
		return false
	}
	return s.journal.Unresolved() || slices.ContainsFunc(s.journal.Entries, func(e journal.Entry) bool {
		return e.Phase == journal.Committed && e.DischargedBy == ""
	})
}

// checkStorage is the same exact protected-state check for the journal owner.
// In contrast to authority check it permits observing unfinished work.
//
// It reads every file a grant depends on and compares its bytes with what this
// Store holds, however lately it did: a running command asks ten times a second.
// The reads are there to see a change this Store did not make, so nothing short
// of the bytes proves there was none. A file's identity, size and times do not
// prove them unchanged on every filesystem; a generation file would tell only of
// writers that keep it; and the Store's own memory only of its own changes. For
// each running command that is seven files read ten times a second and, on
// hosted Linux, under 1% of a core; for eight, about 3%.
//
// Verifying the directory and lock around each file is most of the cost: eleven
// times some 8 µs of about 115 µs on hosted Linux. Once before and once after
// all the reads would save two thirds, about 3 s of CPU for each hour a command
// runs, and is not done: a directory swapped away and back between two reads
// would go unnoticed.
func (s *Repo) checkStorage(ctx context.Context) error {
	if ctx == nil {
		return fault.Unavailable()
	}
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if s.closed || s.poisoned {
		return fault.Unavailable()
	}
	raw, err := s.disk.Read()
	if err != nil || disk.Digest(raw) != s.digest {
		s.poisoned = true
		return fault.Refuse(err)
	}
	marked, err := s.disk.JournalMarked()
	if err != nil {
		s.poisoned = true
		return err
	}
	if s.journalPresent {
		if !marked {
			s.poisoned = true
			return fault.Unavailable()
		}
		data, e := s.disk.ReadJournal()
		if e != nil || disk.Digest(data) != s.journalDigest {
			s.poisoned = true
			return fault.Refuse(e)
		}
	} else if marked {
		// The transition owner does not adopt a journal installed by another task.
		s.poisoned = true
		return fault.Unavailable()
	}
	if err := s.checkStopStorage(); err != nil {
		return err
	}
	return nil
}

// TransitionStatus is read-only custody, not a current grant or a caller ACK.
func (s *Repo) TransitionStatus(ctx context.Context) (journal.Custody, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return journal.Custody{}, err
	}
	return journal.Custody{
		Journal:    s.journal.Clone(),
		Present:    s.journalPresent,
		Restricted: s.transitionRestricted(),
		Delivery:   "not_recorded",
	}, nil
}

func (s *Repo) restoreJournal() error {
	marked, err := s.disk.JournalMarked()
	if err != nil {
		return err
	}
	raw, err := s.disk.ReadJournal()
	if errors.Is(err, os.ErrNotExist) {
		if marked {
			return fault.Unavailable()
		}
		s.journal = journal.Journal{Entries: []journal.Entry{}}
		return nil // legacy: no continuity may be inferred from absence
	}
	if err != nil {
		return err
	}
	parsed, err := document.DecodeJournal(s.binding, raw)
	if err != nil {
		return err
	}
	if err = s.disk.QualifyJournal(raw); err != nil {
		return err
	}
	if !marked { // crash after first intent but before marker durability
		if err = s.disk.MarkJournal(); err != nil {
			return err
		}
	}
	s.journal = parsed
	s.journalDigest = disk.Digest(raw)
	s.journalPresent = true
	return nil
}
