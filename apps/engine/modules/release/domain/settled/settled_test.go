package settled

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

var (
	source = release.Build{Digest: "s", Version: "1.0.0", BuildID: "source"}
	target = release.Build{Digest: "t", Version: "1.0.1", BuildID: "target"}
	op     = release.Operation{ID: strings.Repeat("a", 32), Source: source, Target: target}
)

func running(build release.Build) selection.Running {
	return selection.Running{Installed: selection.Installed{Version: build.Version}, BuildID: build.BuildID}
}

func TestAnUpdateEndedAsTheInstalledBuildThatRunsSays(t *testing.T) {
	other := release.Build{Digest: "o", Version: "1.0.2", BuildID: "other"}
	for name, row := range map[string]struct {
		installed *release.Build
		runs      release.Build
		want      string
	}{
		"the target":                  {&target, target, Completed},
		"the source":                  {&source, source, RolledBack},
		"neither":                     {nil, source, ""},
		"another build":               {&other, other, ""},
		"the target, the source runs": {&target, source, ""},
		"the source, the target runs": {&source, target, ""},
	} {
		if got := Settled(op, row.installed, running(row.runs)); got != row.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestAMarkerNamesOnlyWhatIsInTheRoot(t *testing.T) {
	const root = "/profile/installed-updates"
	for name, row := range map[string]struct {
		marker Marker
		id     string
		ok     bool
	}{
		"an archive":          {Marker{Formed: true, Handle: root + "/a.zip"}, "", true},
		"a copy too":          {Marker{Formed: true, Handle: root + "/a.zip", OperationRoot: root + "/" + op.ID}, op.ID, true},
		"no known form":       {Marker{Handle: root + "/a.zip"}, "", false},
		"a foreign archive":   {Marker{Formed: true, Handle: "/elsewhere/a.zip"}, "", false},
		"a way out":           {Marker{Formed: true, Handle: root + "/../a.zip"}, "", false},
		"a foreign copy":      {Marker{Formed: true, Handle: root + "/a.zip", OperationRoot: "/elsewhere/" + op.ID}, "", false},
		"a copy of no update": {Marker{Formed: true, Handle: root + "/a.zip", OperationRoot: root + "/captures"}, "captures", false},
	} {
		if id, ok := row.marker.Copy(root); ok != row.ok || ok && id != row.id {
			t.Errorf("%s: %q %v", name, id, ok)
		}
	}
}

func TestOnlyWhatARestartMakesFirstIsUntouched(t *testing.T) {
	for _, row := range []struct {
		entries              []string
		untouched, removable bool
	}{
		{nil, true, true},
		{[]string{Binding, Copy}, true, true},
		{[]string{Binding, Copy, Log}, false, true},
		{[]string{Binding, Copy, "journal.json"}, false, false},
		{[]string{Binding, "previous.app"}, false, false},
	} {
		if Untouched(row.entries) != row.untouched || Removable(row.entries) != row.removable {
			t.Errorf("%q", row.entries)
		}
	}
}

func TestAHelperWithoutANameIsOverOnlyBehindABoot(t *testing.T) {
	const minute = 60_000
	for _, row := range []struct {
		helper        *release.Helper
		written, boot int64
		want          bool
	}{
		{nil, minute, 11*minute + 1, true},
		{nil, minute, 11 * minute, false},
		{nil, minute, minute, false},
		{nil, 11 * minute, minute, false},
		{&release.Helper{PID: 5}, minute, 100 * minute, false},
	} {
		if Undispatched(Kept{Helper: row.helper}, row.written, row.boot) != row.want {
			t.Errorf("%+v", row)
		}
	}
}

func TestAReceiptIsLeftByAHandInstalledBuild(t *testing.T) {
	later := release.Build{Version: "1.0.2", BuildID: "later"}
	receipt := func(phase, seen string) Receipt {
		return Receipt{Kept: Kept{Operation: &op}, Phase: phase, Running: seen}
	}
	for name, row := range map[string]struct {
		receipt Receipt
		runs    release.Build
		want    bool
	}{
		"a later build":               {receipt(Completed, "target"), later, true},
		"one behind a rollback":       {receipt(RolledBack, "source"), later, true},
		"a phase that is no end":      {receipt("launch_requested", "target"), later, false},
		"an end that nobody saw":      {receipt(Completed, "source"), later, false},
		"a rollback that nobody saw":  {receipt(RolledBack, "target"), later, false},
		"no operation":                {Receipt{Phase: Completed, Running: "target"}, later, false},
		"the target itself":           {receipt(Completed, "target"), release.Build{Version: "1.0.2", BuildID: "target"}, false},
		"the same version":            {receipt(Completed, "target"), release.Build{Version: "1.0.1", BuildID: "later"}, false},
		"an older version":            {receipt(Completed, "target"), release.Build{Version: "0.9.0", BuildID: "later"}, false},
		"a version that has no place": {receipt(Completed, "target"), release.Build{Version: "none", BuildID: "later"}, false},
	} {
		if got := row.receipt.Superseded(running(row.runs)); got != row.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	completed, unseen := receipt(Completed, "target"), receipt(Completed, "source")
	next := release.Operation{ID: "next", Source: target, Target: later}
	byHand := release.Operation{ID: "next", Source: later, Target: later}
	foreign := release.Operation{ID: "next", Source: release.Build{Version: "0.9.0", BuildID: "older"}, Target: later}
	if !completed.Precedes(next) || !completed.Precedes(byHand) || completed.Precedes(foreign) || completed.Precedes(op) || unseen.Precedes(byHand) {
		t.Error("precedes")
	}
}

func TestADownloadIsThatOfTheReadyUpdate(t *testing.T) {
	manifest := selection.Manifest{BuildID: "target", ArchiveSha256: "archive"}
	intent := delivery.Intent{BuildID: "target", ArchiveSHA256: "archive", Folder: &delivery.Folder{ID: "one"}}
	if Conflicts(intent, Kept{ID: "one"}, manifest) {
		t.Error("its own")
	}
	if !Conflicts(intent, Kept{ID: "two"}, manifest) || !Conflicts(intent, Kept{ID: "one", Operation: &op}, manifest) {
		t.Error("another")
	}
}

func TestOnlyAPlainOfferIsReplaced(t *testing.T) {
	released, held := true, false
	offer := func(change func(*Kept)) Kept {
		is := Kept{ID: "one", Handle: "/root/download-one/github-updates/a.zip", Released: &held, Named: true}
		change(&is)
		return is
	}
	intent := func(id string) delivery.Intent { return delivery.Intent{Folder: &delivery.Folder{ID: id}} }
	if !Replaces(intent("two"), offer(func(*Kept) {}), "/root") {
		t.Error("a plain offer")
	}
	if Replaces(intent("one"), offer(func(*Kept) {}), "/root") || Replaces(delivery.Intent{}, offer(func(*Kept) {}), "/root") {
		t.Error("its own download, or one without a folder")
	}
	for name, change := range map[string]func(*Kept){
		"an operation":                func(k *Kept) { k.Operation = &op },
		"a preparation":               func(k *Kept) { k.Preparation = &op },
		"a helper":                    func(k *Kept) { k.Helper = &release.Helper{} },
		"an archive given up":         func(k *Kept) { k.Released = &released },
		"an archive given up now":     func(k *Kept) { k.GivenUp = true },
		"no download":                 func(k *Kept) { k.ID = "" },
		"an archive of another":       func(k *Kept) { k.Handle = "/root/download-two/github-updates/a.zip" },
		"an archive in another place": func(k *Kept) { k.Handle = "/root/download-one/a.zip" },
		"an archive of another root":  func(k *Kept) { k.Handle = "/other/download-one/github-updates/a.zip" },
	} {
		if Replaces(intent("two"), offer(change), "/root") {
			t.Error(name)
		}
	}
}

func TestUnverifiedSaysWhyAKeptPackageIsNotOffered(t *testing.T) {
	failure := func(reason download.Reason, unknown bool) error {
		return &delivery.Failure{Code: delivery.PackageRefused, Reason: string(reason), Unknown: unknown}
	}
	for name, c := range map[string]struct {
		err  error
		want delivery.Code
	}{
		"no error":               {nil, delivery.StagingUnknown},
		"not a delivery failure": {errors.New("private"), delivery.StagingUnknown},
		"nil failure":            {(*delivery.Failure)(nil), delivery.StagingUnknown},
		"wrapped nil failure":    {fmt.Errorf("check: %w", (*delivery.Failure)(nil)), delivery.StagingUnknown},
		"unknown":                {failure(download.ReasonCapacity, true), delivery.StagingUnknown},
		"capacity":               {failure(download.ReasonCapacity, false), VerificationBlocked},
		"disk":                   {failure(download.ReasonDisk, false), delivery.NoRoom},
		"wrapped":                {fmt.Errorf("check: %w", failure(download.ReasonDisk, false)), delivery.NoRoom},
		"any other":              {failure("mismatch", false), PackageInvalid},
		"no reason":              {failure("", false), PackageInvalid},
	} {
		var got *delivery.Failure
		if !errors.As(Unverified(c.err), &got) || *got != *delivery.Uncertain(c.want) {
			t.Errorf("%s: got %+v want %s", name, got, c.want)
		}
	}
}
