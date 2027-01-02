package access

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

func TestRestoreBarrierFailureDoesNotEnableUnknownPublishedAuthority(t *testing.T) {
	for _, kind := range []string{"file-sync", "directory-sync", "post-sync-race"} {
		t.Run(kind, func(t *testing.T) {
			f := fixtureState(t)
			approve(t, f)
			f.store.disk.syncDirectory = func(int) error { return unix.EIO }
			p, original := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
				Revision:    1,
				Admission:   f.admission,
				Participant: f.participant,
			})
			if p != nil || !OutcomeUnknown(original) {
				t.Fatal("publication was not retained as unknown")
			}
			f.store.Close()
			file := filepath.Join(f.root, stateName)
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			fileSyncs, dirSyncs := 0, 0
			factory := func(root string) (*disk, error) {
				d, err := openDisk(root)
				if err != nil {
					return nil, err
				}
				d.syncSnapshot = func(fd int) error {
					fileSyncs++
					if kind == "file-sync" {
						return unix.EIO
					}
					return unix.Fsync(fd)
				}
				d.syncDirectory = func(fd int) error {
					dirSyncs++
					if kind == "directory-sync" {
						return unix.EIO
					}
					if err := unix.Fsync(fd); err != nil {
						return err
					}
					if kind == "post-sync-race" {
						return os.WriteFile(file, []byte("{corrupt-after-sync"), 0600)
					}
					return nil
				}
				return d, nil
			}
			owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
			if owner != nil {
				owner.Close()
				t.Fatal("failed restore barrier enabled authority")
			}
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
			if !OutcomeUnknown(original) || fileSyncs != 1 || (kind == "file-sync" && dirSyncs != 0) || (kind != "file-sync" && dirSyncs != 1) {
				t.Fatal("restore bypassed durability guard or changed original outcome")
			}
			after, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if kind != "post-sync-race" && string(after) != string(before) {
				t.Fatal("failed reconciliation replayed or rewrote the admission")
			}
			entries, err := os.ReadDir(f.root)
			if err != nil || len(entries) != 2 {
				t.Fatal("restore created a second journal or publication")
			}
		})
	}
}
func TestRestoreMustSyncExactObservedFileAndDirectoryBeforeUse(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	f.store.disk.syncDirectory = func(int) error { return unix.EIO }
	_, original := f.store.Admit(context.Background(), repoport.AdmitParticipantParams{
		Revision:    1,
		Admission:   f.admission,
		Participant: f.participant,
	})
	if !OutcomeUnknown(original) {
		t.Fatal("expected publication unknown")
	}
	f.store.Close()
	raw, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	calls := []string{}
	factory := func(root string) (*disk, error) {
		d, err := openDisk(root)
		if err != nil {
			return nil, err
		}
		d.syncSnapshot = func(fd int) error { calls = append(calls, "file"); return unix.Fsync(fd) }
		d.syncDirectory = func(fd int) error { calls = append(calls, "directory"); return unix.Fsync(fd) }
		return d, nil
	}
	owner, err := openWithDisk(f.root, testBinding, f.clock, false, factory)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if strings.Join(calls, ",") != "file,directory" {
		t.Fatal("visible bytes promoted before native durability barrier")
	}
	if status(t, owner).Revision != 2 || snapshot(t, owner, "main").Participant == nil || !OutcomeUnknown(original) {
		t.Fatal("restore replayed admission or rewrote its original unknown result")
	}
	after, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil || string(after) != string(raw) {
		t.Fatal("restore did not observe the exact original publication")
	}
}

func TestPublicationRefusalKindStaysARefusal(t *testing.T) {
	err := &publicationRefusal{cause: errors.New("unclassified native cause")}
	if got := kernel.Of(err); got != kernel.Refused {
		t.Fatalf("publication refusal classified %v, want Refused", got)
	}
	if got := (*publicationRefusal)(nil).Kind(); got != kernel.Unknown {
		t.Fatalf("nil publication refusal classified %v, want Unknown", got)
	}
}

// A store is never made over what only a served profile leaves without one.
func TestCreateRefusesOverWhatOnlyAServedProfileLeaves(t *testing.T) {
	left := map[string]string{lockName: journalMarker}
	for _, name := range []string{
		transitionName, stopLedgerName, stopWitnessName,
		"computer-connection-check.json", "computer-connection-check.present",
		"computer-connection-check-history.json", "computer-connection-check-history.present",
	} {
		left[name] = "{}"
	}
	for name, content := range left {
		t.Run(name, func(t *testing.T) {
			root := privateAccessRoot(t)
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if s, err := Create(root, testBinding, newClock()); err == nil {
				s.Close()
				t.Fatal("created over it")
			}
			if _, err := os.Lstat(filepath.Join(root, stateName)); !os.IsNotExist(err) {
				t.Fatal("a store was made", err)
			}
		})
	}
}
