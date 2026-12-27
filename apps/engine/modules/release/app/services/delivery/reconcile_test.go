package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
)

const (
	folderName = "download-" + name
	removing   = folderName + ".removing"
)

// abandoned is a machine on which a download was cut off.
func abandoned() *machine {
	m := newMachine()
	is := made
	m.pending = &delivery.Intent{Written: 5, Folder: &delivery.Folder{Step: delivery.Verifying, ID: name, Producer: delivery.Producer{PID: 9}, Identity: &is}}
	m.folders[folderName] = repo.DeliveryFound{Identity: made, Private: true}
	return m
}

func (m *machine) reconcile(t *testing.T) error {
	t.Helper()
	s := m.service()
	if _, err := s.Cleanup(t.Context(), CleanupCommand{Root: root}); err != nil {
		t.Fatal(err)
	}
	_, err := s.Reconcile(t.Context(), ReconcileCommand{Root: root})
	return err
}

func TestAnAbandonedDownloadIsRemovedAndRemembered(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*machine)
		steps  []string
	}{
		"its folder":         {func(*machine) {}, []string{"retire", "interrupted", "settle"}},
		"its folder is gone": {func(m *machine) { clear(m.folders) }, []string{"interrupted", "settle"}},
		"cut off while it was removed": {func(m *machine) {
			m.folders[removing] = m.folders[folderName]
			delete(m.folders, folderName)
		}, []string{"remove", "interrupted", "settle"}},
		"the disk was numbered anew": {func(m *machine) { m.pending.Folder.Identity.Device = "7" }, []string{"retire", "interrupted", "settle"}},
		"the disk was numbered anew while it was removed": {func(m *machine) {
			m.pending.Folder.Identity.Device = "7"
			m.folders[removing] = m.folders[folderName]
			delete(m.folders, folderName)
		}, []string{"remove", "interrupted", "settle"}},
		"cut off before the folder was recorded": {func(m *machine) { m.pending.Folder.Identity = nil }, []string{"drop", "interrupted", "settle"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := abandoned()
			test.change(m)
			if err := m.reconcile(t); err != nil {
				t.Fatal(err)
			}
			m.took(t, test.steps...)
			m.clean(t)
		})
	}
}

func TestWhatIsNotProvenStays(t *testing.T) {
	other := delivery.Identity{Device: "1", Inode: "7", Birth: "3"}
	incomplete := func(m *machine) lease.Report {
		report := m.whole()
		report.Faults = make([]lease.Fault, 1)
		return report
	}
	// tombstone is the very folder under the name it has while it is removed, and
	// cleanups that say something else of it.
	tombstone := func(say func(*lease.Report)) func(*machine) {
		return func(m *machine) {
			m.folders[removing] = m.folders[folderName]
			delete(m.folders, folderName)
			m.report = func(int) lease.Report {
				report := m.whole()
				say(&report)
				return report
			}
		}
	}
	for name, test := range map[string]struct {
		change func(*machine)
		code   delivery.Code
	}{
		"an extraction that may work in a folder that was being removed": {tombstone(func(report *lease.Report) {
			report.Kept = []lease.Kept{{Entry: root + "/" + removing + "/verified-x"}}
		}), delivery.ExtractionUnconfirmed},
		"a folder that was being removed and is not read": {tombstone(func(report *lease.Report) {
			report.Skip(root + "/" + removing)
		}), delivery.ExtractionUnconfirmed},
		"a folder that was being removed and is not seen": {tombstone(func(report *lease.Report) {
			report.Scanned = report.Scanned[:1]
		}), delivery.ExtractionUnconfirmed},
		"a producer at work":        {func(m *machine) { m.alive = true }, delivery.ProducerUnconfirmed},
		"an old record":             {func(m *machine) { m.pending.Folder = nil }, delivery.ProducerUnconfirmed},
		"no record":                 {func(m *machine) { m.pending = nil }, delivery.StagingUnknown},
		"a record that is not read": {func(m *machine) { m.fails["pending"] = errDisk }, delivery.StagingUnknown},
		"a first cleanup that did not finish": {func(m *machine) {
			m.report = func(call int) lease.Report {
				if call == 1 {
					return incomplete(m)
				}
				return m.whole()
			}
		}, delivery.ExtractionUnconfirmed},
		"a second cleanup that did not finish": {func(m *machine) {
			m.report = func(call int) lease.Report {
				if call == 2 {
					return incomplete(m)
				}
				return m.whole()
			}
		}, delivery.ExtractionUnconfirmed},
		"an extraction that may work": {func(m *machine) {
			m.report = func(int) lease.Report {
				report := m.whole()
				report.Kept = []lease.Kept{{Entry: at + "/verified-x"}}
				return report
			}
		}, delivery.ExtractionUnconfirmed},
		"another folder of that name": {func(m *machine) {
			m.folders[folderName] = repo.DeliveryFound{Identity: other, Private: true}
		}, delivery.FolderChanged},
		"another birth": {func(m *machine) { m.pending.Folder.Identity.Birth = "4" }, delivery.FolderChanged},
		"a folder on another disk": {func(m *machine) {
			m.report = func(int) lease.Report {
				report := m.whole()
				report.Root.Device = 7
				return report
			}
		}, delivery.FolderChanged},
		"another disk number and no birth": {func(m *machine) {
			m.pending.Folder.Identity = &delivery.Identity{Device: "7", Inode: "2", Birth: "0"}
			m.folders[folderName] = repo.DeliveryFound{Identity: delivery.Identity{Device: "1", Inode: "2", Birth: "0"}, Private: true}
		}, delivery.FolderChanged},
		"a folder that others enter": {func(m *machine) {
			m.folders[folderName] = repo.DeliveryFound{Identity: made}
		}, delivery.StagingUnknown},
		"another folder while it was removed": {func(m *machine) {
			m.folders[removing] = repo.DeliveryFound{Identity: other, Private: true}
		}, delivery.FolderDisplaced},
		"a folder of unknown identity that holds something": {func(m *machine) {
			m.pending.Folder.Identity = nil
			m.fails["drop"] = errDisk
		}, delivery.StagingUnknown},
		"a folder exchanged while it is removed": {func(m *machine) {
			m.fails["retire"] = delivery.Uncertain(delivery.FolderDisplaced)
		}, delivery.FolderDisplaced},
		"a folder that cannot be read": {func(m *machine) { m.fails["look"] = errDisk }, delivery.StagingUnknown},
		"no record of the end":         {func(m *machine) { m.fails["interrupted"] = errDisk }, delivery.StagingUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			m := abandoned()
			test.change(m)
			pending := m.pending
			_, removed := m.folders[removing]
			fails(t, m.reconcile(t), test.code, true)
			if m.pending != pending {
				t.Error("the record is gone")
			}
			if removed {
				m.took(t)
				if _, stays := m.folders[removing]; !stays {
					t.Error("the folder is gone")
				}
			}
		})
	}
}

func TestReconcileNeedsTheCleanupOfThisStart(t *testing.T) {
	m := abandoned()
	_, err := m.service().Reconcile(t.Context(), ReconcileCommand{Root: root})
	fails(t, err, delivery.ExtractionUnconfirmed, true)
	m.took(t)
}

func TestReconcileKeepsReplacementAfterInterruption(t *testing.T) {
	m := abandoned()
	m.replaceAt = "interrupted"
	fails(t, m.reconcile(t), delivery.StagingUnknown, true)
	if m.pending == nil || m.pending.BuildID != "replacement" {
		t.Fatal("lost replacement")
	}
	m.took(t, "retire", "interrupted")
}

func TestReconcileKeepsArchiveOfferedDuringCleanup(t *testing.T) {
	m := abandoned()
	m.report = func(n int) lease.Report {
		if n == 2 {
			m.ready = &delivery.Ready{ID: name}
		}
		return m.whole()
	}
	fails(t, m.reconcile(t), delivery.StagingUnknown, true)
	if m.pending == nil || m.ready == nil || len(m.folders) != 1 {
		t.Fatal("lost published download")
	}
	m.took(t)
}
