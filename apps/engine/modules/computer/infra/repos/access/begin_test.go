package access

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// A first write killed between its witness and its journal's name is finished
// by the next opening from its own bytes; anything else in that place leaves
// the orphan refused, and nothing is finished without the witness.
func TestAFirstWriteKilledAfterItsWitnessIsFinished(t *testing.T) {
	stops := func(t *testing.T, f stateFixture) []byte {
		t.Helper()
		_, raw, err := f.store.admission(stopStoreRequest(f, 1))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for name, entry := range map[string]struct {
		witnessed witnessed
		bytes     func(*testing.T, stateFixture) []byte
	}{"stop": {stopJournal, stops}} {
		for _, left := range []string{"whole", "cut short", "no witness"} {
			t.Run(name+", "+left, func(t *testing.T) {
				f := fixtureState(t)
				approve(t, f)
				w := entry.witnessed
				raw := entry.bytes(t, f)
				if left == "cut short" {
					raw = raw[:len(raw)/2]
				}
				if left != "no witness" {
					if err := f.store.disk.mark(w); err != nil {
						t.Fatal(err)
					}
				}
				if err := f.store.disk.stage(w.first(), raw); err != nil {
					t.Fatal(err)
				}
				if err := f.store.Close(); err != nil {
					t.Fatal(err)
				}
				s, err := Open(f.root, testBinding, f.clock)
				if s != nil {
					t.Cleanup(func() {
						if err := s.Close(); err != nil {
							t.Error(err)
						}
					})
				}
				named, namedErr := os.ReadFile(filepath.Join(f.root, w.name))
				_, firstErr := os.Lstat(filepath.Join(f.root, w.first()))
				switch left {
				case "whole":
					if err != nil || string(named) != string(raw) || !os.IsNotExist(firstErr) {
						t.Fatal("not finished", err, namedErr, firstErr)
					}
				case "cut short":
					if err == nil || !os.IsNotExist(namedErr) || firstErr != nil {
						t.Fatal("part of a journal took its name", err, namedErr, firstErr)
					}
				default:
					if err != nil || !os.IsNotExist(namedErr) || !os.IsNotExist(firstErr) {
						t.Fatal("a journal without its witness", err, namedErr, firstErr)
					}
				}
			})
		}
	}
}

// Bytes that could not have been a first write stand in for no lost journal.
func TestOnlyAFirstWriteIsFinished(t *testing.T) {
	for name, entry := range map[string]struct {
		witnessed witnessed
		bytes     func(*testing.T, stateFixture) []byte
	}{
		"an empty stop ledger": {stopJournal, func(t *testing.T, _ stateFixture) []byte {
			raw, err := encodeStopLedger(testBinding, journal.StopLedger{Entries: []journal.StopEntry{}})
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}},
		"a stop past its admission": {stopJournal, func(t *testing.T, f stateFixture) []byte {
			r := admittedStop(t, f, 1)
			entry, _ := f.store.stops.Find(r.OperationID)
			entry.Phase = journal.StopEffectIntent
			if err := f.store.AdvanceStop(context.Background(), r.OperationID, entry); err != nil {
				t.Fatal(err)
			}
			ledger := filepath.Join(f.root, stopLedgerName)
			raw, err := os.ReadFile(ledger)
			if err == nil {
				err = errors.Join(os.Remove(ledger), os.Remove(filepath.Join(f.root, stopWitnessName)))
			}
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			w := entry.witnessed
			raw := entry.bytes(t, f)
			if err := errors.Join(f.store.disk.mark(w), f.store.disk.stage(w.first(), raw), f.store.Close()); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(f.root, testBinding, f.clock); err == nil {
				s.Close()
				t.Fatal("taken for a first write")
			}
			if _, err := os.Lstat(filepath.Join(f.root, w.name)); !os.IsNotExist(err) {
				t.Fatal("the bytes took the journal's name", err)
			}
		})
	}
}
