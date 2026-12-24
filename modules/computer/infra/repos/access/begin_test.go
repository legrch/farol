package access

import (
	"os"
	"path/filepath"
	"testing"

	check "github.com/legrch/farol/modules/computer/domain/connector"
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
		raw, err := encodeConnectionCheckHistory(testBinding, check.Journal{Entries: []check.Entry{}}, "")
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
