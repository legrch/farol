package delivery

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestADownloadIsRecordedBeforeEveryStep(t *testing.T) {
	m := newMachine()
	var received int64
	told := 0
	got, err := m.found(t).Download(t.Context(), DownloadCommand{
		Root: root, BuildID: "build", Received: func(bytes int64) { received = bytes }, Verifying: func() { told++ },
	})
	if err != nil || *got != (DownloadResult{Handle: at + "/handle", ID: name}) || received != 7 || told != 1 {
		t.Fatalf("%+v, %v, %d bytes, told %d times", got, err, received, told)
	}
	m.took(t, "begin downloading", "make", "begin downloading made", "bring", "begin verifying made", "select", "open /download-"+name)
	if f := m.pending.Folder; f.Producer != (delivery.Producer{PID: 9, Start: "start"}) || *f.Identity != made {
		t.Errorf("%+v", f)
	}
}

func TestAKnownFailureLeavesNothing(t *testing.T) {
	mismatch := &download.Failure{Refusal: selection.PackageMismatch, Reason: download.ReasonLength}
	for name, test := range map[string]struct {
		step string
		err  error
		code delivery.Code
	}{
		"no record":           {"begin downloading", errDisk, delivery.FolderUnavailable},
		"no room for it":      {"begin downloading", errFull, delivery.NoRoom},
		"no folder":           {"make", errDisk, delivery.FolderUnavailable},
		"no identity":         {"begin downloading made", errFull, delivery.NoRoom},
		"another archive":     {"bring", mismatch, delivery.PackageRefused},
		"a cut transfer":      {"bring", download.Refuse(selection.NetworkFailure, ""), "UPDATE_NETWORK_FAILURE"},
		"no record of a step": {"begin verifying made", errFull, delivery.NoRoom},
		"another package":     {"open /download-" + "0123456789abcdef0123456789abcdef", mismatch, delivery.PackageRefused},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine()
			s := m.found(t)
			m.fails[test.step] = test.err
			_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
			fails(t, err, test.code, false)
			m.clean(t)
			if s.opened != nil {
				t.Error("a package is held")
			}
		})
	}
}

func TestAnUnknownFailureLeavesEverythingForTheNextStart(t *testing.T) {
	for name, fail := range map[string]map[string]error{
		"the archive":                 {"bring": &download.Failure{Refusal: selection.PackageMismatch, Unknown: true}},
		"the package":                 {"open /download-0123456789abcdef0123456789abcdef": &download.Failure{Refusal: selection.PackageMismatch, Unknown: true}},
		"a new error":                 {"bring": errDisk},
		"the removal":                 {"bring": download.Refuse(selection.NetworkFailure, ""), "retire": errDisk},
		"the settling":                {"bring": download.Refuse(selection.NetworkFailure, ""), "settle": errDisk},
		"the taking back of a folder": {"begin downloading made": errDisk, "drop": errDisk},
		"the taking back of a record": {"make": errDisk, "settle": errDisk},
		"a record that is not read":   {"make": errDisk, "pending": errDisk},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine()
			s := m.found(t)
			m.fails = fail
			_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
			fails(t, err, delivery.StagingUnknown, true)
			if m.pending == nil {
				t.Error("nothing says that a download began")
			}
		})
	}
}

// A folder can be there although the step that made it failed. Without the
// certainty that it is not, its record is all that leads the next start to it.
func TestAFolderThatMayBeThereKeepsItsRecord(t *testing.T) {
	folder := (&delivery.Folder{ID: name}).Name()
	for state, arrange := range map[string]func(*machine){
		"made":   func(m *machine) { m.folders[folder] = repo.DeliveryFound{Identity: made, Private: true} },
		"unread": func(m *machine) { m.fails["look"] = errDisk },
	} {
		t.Run(state, func(t *testing.T) {
			m := newMachine()
			s := m.found(t)
			m.fails["make"] = errDisk
			arrange(m)
			before := len(m.folders)
			_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
			fails(t, err, delivery.StagingUnknown, true)
			m.took(t, "begin downloading", "make")
			if m.pending == nil || m.pending.Folder.Identity != nil || len(m.folders) != before {
				t.Errorf("the record of the folder is gone: %+v, %v", m.pending, m.folders)
			}
		})
	}
}

func TestADownloadThatIsGivenUpAsksNothing(t *testing.T) {
	m := newMachine()
	s := m.found(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := s.Download(ctx, DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.Cancelled, false)
	m.clean(t)
	m.took(t)
}

func TestAProducerThatCannotNameItselfDownloadsNothing(t *testing.T) {
	m := newMachine()
	s := m.found(t)
	m.fails["self"] = errDisk
	_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.ProducerUnidentified, false)
	m.took(t)
}

func TestADownloadLeavesTheRecordOfAnotherAlone(t *testing.T) {
	m := newMachine()
	s := m.found(t)
	m.fails["bring"], m.fails["retire"] = download.Refuse(selection.NetworkFailure, ""), errDisk
	_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.StagingUnknown, true)
	first := m.pending
	if first == nil || len(m.folders) != 1 {
		t.Fatal("the first download left nothing to protect")
	}
	clear(m.fails)
	m.steps = nil
	s.ID = func() string { return "fedcba9876543210fedcba9876543210" }
	_, err = s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.StagingUnknown, true)
	m.took(t)
	if m.pending != first || len(m.folders) != 1 {
		t.Errorf("the first download's record is gone: %+v, %v", m.pending, m.folders)
	}
}

func TestADownloadNeedsACertainAbsenceOfARecord(t *testing.T) {
	m := newMachine()
	s := m.found(t)
	m.fails["no pending"] = errDisk
	_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.StagingUnknown, true)
	m.took(t)
}

func TestADownloadWaitsForTheOpenedPackage(t *testing.T) {
	m := newMachine()
	s := m.found(t)
	if _, err := s.Verify(t.Context(), VerifyCommand{Root: root, Handle: root + "/kept", Manifest: newer}); err != nil {
		t.Fatal(err)
	}
	held := s.opened
	m.steps = nil
	_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.PackageRefused, false)
	m.took(t)
	if s.opened != held {
		t.Error("the opened package is no longer held")
	}
}

func TestFailedDownloadDoesNotSettleAReplacedPending(t *testing.T) {
	m := newMachine()
	s := m.found(t)
	replacement := &delivery.Intent{BuildID: "replacement"}
	m.during = func() { m.pending = replacement }
	m.fails["bring"] = download.Refuse(selection.NetworkFailure, "")
	_, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"})
	fails(t, err, delivery.StagingUnknown, true)
	if m.pending != replacement {
		t.Errorf("replacement pending was settled: %+v", m.pending)
	}
	if len(m.folders) != 1 {
		t.Errorf("archive was removed: %v", m.folders)
	}
}
