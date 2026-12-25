package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestClearedNeedsAWholeCleanupThatKeptNothingThere(t *testing.T) {
	const root, folder = "/u/installed-updates", "/u/installed-updates/download-a"
	at := lease.Place{Path: folder, Device: 1, Inode: 2}
	whole := func(change func(*lease.Report)) lease.Report {
		report := lease.Report{Root: &lease.Place{Path: root}, Scanned: []lease.Place{{Path: root}, at}}
		if change != nil {
			change(&report)
		}
		return report
	}
	for name, test := range map[string]struct {
		report         lease.Report
		present, known bool
	}{
		"cleared":               {whole(nil), true, true},
		"no such folder":        {whole(func(r *lease.Report) { r.Scanned = r.Scanned[:1] }), false, true},
		"root not read":         {whole(func(r *lease.Report) { r.Scanned = r.Scanned[1:] }), false, false},
		"no root":               {whole(func(r *lease.Report) { r.Root = nil }), false, false},
		"a fault":               {whole(func(r *lease.Report) { r.Faults = make([]lease.Fault, 1) }), false, false},
		"not read to the end":   {whole(func(r *lease.Report) { r.Unscanned = []string{folder} }), false, false},
		"kept there":            {whole(func(r *lease.Report) { r.Kept = []lease.Kept{{Entry: folder + "/verified-x"}} }), false, false},
		"kept somewhere else":   {whole(func(r *lease.Report) { r.Kept = []lease.Kept{{Entry: root + "/verified-x"}} }), true, true},
		"kept in a longer name": {whole(func(r *lease.Report) { r.Kept = []lease.Kept{{Entry: folder + "b/verified-x"}} }), true, true},
	} {
		if place, present, known := Cleared(test.report, root, folder); present != test.present || known != test.known || present && place != at {
			t.Errorf("%s: %v, present %v, known %v", name, place, present, known)
		}
	}
}

func TestAnIdentityIsThatOfThePlace(t *testing.T) {
	is := &Identity{Device: "1", Inode: "18446744073709551615"}
	if !is.Is(lease.Place{Device: 1, Inode: 1<<64 - 1}) || is.Is(lease.Place{Device: 1, Inode: 1}) || (*Identity)(nil).Is(lease.Place{}) {
		t.Fatal("another place is taken for the folder")
	}
}

func TestARecordNamesAFolderByWhatABootDoesNotChange(t *testing.T) {
	found := Identity{Device: "1", Inode: "2", Birth: "3"}
	for name, test := range map[string]struct {
		recorded *Identity
		found    Identity
		want     bool
	}{
		"the same":                    {&Identity{"1", "2", "3"}, found, true},
		"another number of the disk":  {&Identity{"7", "2", "3"}, found, true},
		"another inode":               {&Identity{"1", "4", "3"}, found, false},
		"another birth":               {&Identity{"1", "2", "4"}, found, false},
		"on another disk":             {&Identity{"1", "2", "3"}, Identity{"7", "2", "3"}, false},
		"no birth, the same":          {&Identity{"1", "2", "0"}, Identity{"1", "2", "0"}, true},
		"no birth, another disk":      {&Identity{"7", "2", "0"}, Identity{"1", "2", "0"}, false},
		"no birth in the record only": {&Identity{"1", "2", "0"}, found, false},
		"nothing recorded":            {nil, found, false},
	} {
		if test.recorded.Names(test.found, 1) != test.want {
			t.Error(name)
		}
	}
}

func TestOnlyARecordWithAStepIsClaimed(t *testing.T) {
	for _, step := range []Step{Downloading, Verifying} {
		if !(&Folder{Step: step}).Claimable() {
			t.Errorf("%s is not claimed", step)
		}
	}
	if (&Folder{}).Claimable() || (*Folder)(nil).Claimable() {
		t.Error("a record that says too little is claimed")
	}
	if got := (Folder{ID: "ab"}).Name(); got != "download-ab" {
		t.Error(got)
	}
}

func TestAnIntentIsForOneRelease(t *testing.T) {
	m := selection.Manifest{BuildID: "b", ArchiveSha256: "a"}
	for name, test := range map[string]struct {
		intent *Intent
		want   bool
	}{
		"it":              {&Intent{BuildID: "b", ArchiveSHA256: "a", Folder: &Folder{}}, true},
		"another build":   {&Intent{BuildID: "c", ArchiveSHA256: "a", Folder: &Folder{}}, false},
		"another archive": {&Intent{BuildID: "b", ArchiveSHA256: "c", Folder: &Folder{}}, false},
		"no folder":       {&Intent{BuildID: "b", ArchiveSHA256: "a"}, false},
		"none":            {nil, false},
	} {
		if test.intent.For(m) != test.want {
			t.Error(name)
		}
	}
}
