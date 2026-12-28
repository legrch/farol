package access

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	stop "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/pkg/descriptor"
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
	checks := func(t *testing.T, _ stateFixture) []byte {
		t.Helper()
		first, _, err := check.Journal{Entries: []check.Entry{}}.Begin(checkRequest(1))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encodeConnectionCheckHistory(testBinding, first, "")
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for name, journal := range map[string]struct {
		witnessed witnessed
		bytes     func(*testing.T, stateFixture) []byte
	}{"stop": {stopJournal, stops}, "connection checks": {historyCheckFile.witnessed(), checks}} {
		for _, left := range []string{"whole", "cut short", "no witness"} {
			t.Run(name+", "+left, func(t *testing.T) {
				f := fixtureState(t)
				approve(t, f)
				w := journal.witnessed
				raw := journal.bytes(t, f)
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
	for name, journal := range map[string]struct {
		witnessed witnessed
		bytes     func(*testing.T, stateFixture) []byte
	}{
		"an empty stop ledger": {stopJournal, func(t *testing.T, _ stateFixture) []byte {
			raw, err := encodeStopLedger(testBinding, stop.StopLedger{Entries: []stop.StopEntry{}})
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}},
		"a stop past its admission": {stopJournal, func(t *testing.T, f stateFixture) []byte {
			r := admittedStop(t, f, 1)
			entry, _ := f.store.stops.Find(r.OperationID)
			entry.Phase = stop.StopEffectIntent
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
		"an empty check history": {historyCheckFile.witnessed(), func(t *testing.T, _ stateFixture) []byte {
			raw, err := encodeConnectionCheckHistory(testBinding, check.Journal{Entries: []check.Entry{}}, "")
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			w := journal.witnessed
			raw := journal.bytes(t, f)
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

// A failure that is reported once the witness may have its name keeps the only
// good bytes: the answer is unknown, and the next opening names them.
func TestAFailureAfterTheWitnessKeepsTheFirstWrite(t *testing.T) {
	ctx := context.Background()
	for name, journal := range map[string]struct {
		witnessed witnessed
		write     func(stateFixture) error
		stands    func(*Store) bool
	}{
		"stop": {
			stopJournal,
			func(f stateFixture) error {
				_, _, err := f.store.BeginStop(ctx, stopStoreRequest(f, 1))
				return err
			},
			func(s *Store) bool {
				status, err := s.StopStatus(ctx)
				return err == nil && status.Restricted && len(status.Ledger.Entries) == 1
			},
		},
		"connection checks": {
			historyCheckFile.witnessed(),
			func(f stateFixture) error {
				_, _, err := f.store.ClaimConnectionCheck(ctx, checkRequest(1))
				return err
			},
			func(s *Store) bool {
				pending, err := s.CheckPending(ctx)
				return err == nil && pending
			},
		},
	} {
		for _, point := range []string{"the witness's rename", "the witness's durability", "the journal's name"} {
			t.Run(name+", "+point, func(t *testing.T) {
				f := fixtureState(t)
				approve(t, f)
				w := journal.witnessed
				blocked := filepath.Join(f.root, w.name)
				// A rename that took effect and reported a failure all the same.
				if point == "the witness's rename" {
					f.store.disk.publishMark = func(dir int, temporary, name string) error {
						if err := descriptor.RenameNew(dir, temporary, name); err != nil {
							return err
						}
						return unix.EIO
					}
				}
				// The first directory sync is the witness's.
				f.store.disk.syncDirectory = func(fd int) error {
					if point == "the witness's durability" {
						return unix.EIO
					}
					// The journal's name is taken before the bytes can have it.
					if err := os.Mkdir(blocked, 0o700); err != nil {
						return err
					}
					return unix.Fsync(fd)
				}
				if err := journal.write(f); !OutcomeUnknown(err) {
					t.Fatal("not unknown", err)
				}
				if err := journal.write(f); err == nil {
					t.Fatal("written again after an unknown outcome")
				}
				if _, err := os.Lstat(filepath.Join(f.root, w.first())); err != nil {
					t.Fatal("the bytes are gone", err)
				}
				if point == "the journal's name" {
					if err := os.Remove(blocked); err != nil {
						t.Fatal(err)
					}
				}
				if s := restored(t, f); !journal.stands(s) {
					t.Fatal("the first write does not stand")
				}
			})
		}
	}
}
