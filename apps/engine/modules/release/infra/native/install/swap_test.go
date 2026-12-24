package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	movenative "github.com/legrch/farol/apps/engine/modules/release/infra/native/move"
)

// placementFixture is an evidence directory with an empty staged.app and a
// temporary directory in place of /Applications.
func placementFixture(t *testing.T) (Files, string, string, string) {
	t.Helper()
	evidence := t.TempDir()
	staged := filepath.Join(evidence, "staged.app")
	if err := os.Mkdir(staged, 0700); err != nil {
		t.Fatal(err)
	}
	applications := t.TempDir()
	return Files{applications: applications}, evidence, staged, applications
}

func TestFilesPlaceIntoApplications(t *testing.T) {
	if (Files{}).applicationsDirectory() != "/Applications" {
		t.Fatal("the zero Files does not place into /Applications")
	}
}

func TestOpenPlacementOrderAndIdentities(t *testing.T) {
	files, evidence, staged, applications := placementFixture(t)
	opened, err := files.OpenPlacement(evidence, staged)
	if err != nil {
		t.Fatal(err)
	}
	p := opened.(*placement)
	for _, tc := range []struct {
		get  func() (installdomain.Identity, error)
		path string
	}{{p.ParentIdentity, evidence}, {p.StageIdentity, staged}, {p.ApplicationsIdentity, applications}} {
		got, err := tc.get()
		f, openErr := openDirectory(tc.path)
		if openErr != nil {
			t.Fatal(openErr)
		}
		want, _ := identity(f)
		f.Close()
		if err != nil || got != want {
			t.Fatalf("%s identity = %+v, %v; want %+v", tc.path, got, err, want)
		}
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*os.File{p.applications, p.stage, p.parent} {
		if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("%s left open: %v", f.Name(), err)
		}
	}
	link := filepath.Join(evidence, "linked.app")
	if err := os.Symlink(staged, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ evidence, staged, applications string }{
		{filepath.Join(evidence, "missing"), staged, applications},
		{evidence, filepath.Join(evidence, "missing.app"), applications},
		{evidence, link, applications},
		{evidence, staged, filepath.Join(applications, "missing")},
	} {
		if p, err := (Files{applications: tc.applications}).OpenPlacement(tc.evidence, tc.staged); p != nil || code(err) != "INSTALL_DIRECTORY_UNAVAILABLE" {
			t.Fatalf("%+v: %v, %v", tc, p, err)
		}
	}
}

func TestPlacementTreeVerification(t *testing.T) {
	files, evidence, staged, applications := placementFixture(t)
	opened, err := files.OpenPlacement(evidence, staged)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	m := installdomain.Manifest{Version: "0.5.20", BuildVersion: "76", ArtifactSha256: strings.Repeat("d", 64), BuildID: strings.Repeat("c", 64)}
	if err := opened.VerifyStage(context.Background(), m); err == nil {
		t.Fatal("empty staged tree verified")
	}
	// Every installed verification failure is unknown; these fail before the
	// signature step, so no codesign runs.
	slot := filepath.Join(applications, "Farol.app")
	if err := opened.VerifyInstalled(context.Background(), slot, m); code(err) != "INSTALL_RESULT_UNKNOWN" {
		t.Fatalf("missing installation: %v", err)
	}
	if err := os.Mkdir(slot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := opened.VerifyInstalled(context.Background(), slot, m); code(err) != "INSTALL_RESULT_UNKNOWN" {
		t.Fatalf("empty installation: %v", err)
	}
}

// The move refuses here before its fence and before any namespace effect:
// the temporary applications directory is not the root-owned shared parent.
func TestPlacementMoveRefusesForeignApplicationsParent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root the temporary directory would be an admissible shared parent")
	}
	files, evidence, staged, applications := placementFixture(t)
	opened, err := files.OpenPlacement(evidence, staged)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	parent, _ := opened.ParentIdentity()
	stage, _ := opened.StageIdentity()
	apps, _ := opened.ApplicationsIdentity()
	if _, err := opened.Prepare(parent, stage, apps, time.Time{}, func(context.Context) error { return nil }); err == nil {
		t.Fatal("move prepared without a deadline")
	}
	fenced := 0
	move, err := opened.Prepare(parent, stage, apps, time.Now().Add(time.Minute), func(context.Context) error { fenced++; return nil })
	if runtime.GOOS != "darwin" {
		// There is no production rename outside darwin.
		if move != nil || err == nil {
			t.Fatalf("move prepared outside darwin: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := move.Run(context.Background())
	if err == nil || fenced != 0 || outcome != (installdomain.MoveOutcome{Failure: true}) || !installdomain.KnownNoEffect(outcome) {
		t.Fatalf("outcome=%+v error=%v fenced=%d", outcome, err, fenced)
	}
	if _, err := os.Lstat(filepath.Join(applications, "Farol.app")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("slot changed: %v", err)
	}
	if _, err := os.Lstat(staged); err != nil {
		t.Fatalf("staged bundle moved: %v", err)
	}
	if again, err := move.Run(context.Background()); err == nil || again != (installdomain.MoveOutcome{Failure: true, Uncertain: true}) {
		t.Fatalf("second run = %+v, %v", again, err)
	}
}

// Every fence refusal is a certain Failure with the refusal's code.
func TestCertainFence(t *testing.T) {
	if err := certain(func(context.Context) error { return nil })(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := certain(func(context.Context) error { return installdomain.New(installdomain.ProductionStillRunning) })(context.Background())
	var failure *movenative.Failure
	if !errors.As(err, &failure) || failure.Code != "INSTALL_PRODUCTION_STILL_RUNNING" || failure.Uncertain || failure.Internal || err.Error() != "INSTALL_PRODUCTION_STILL_RUNNING" {
		t.Fatalf("fence refusal = %#v", err)
	}
}

// outcome with KnownNoEffect is boot's installOutcomeKnownNoEffect, including
// the cancellation rows of legrch/farol#412.
func TestOutcomeClassification(t *testing.T) {
	uncertain := func() error { return &movenative.Failure{Code: "move_uncertain", Uncertain: true} }
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&movenative.Failure{Code: "fence_refused"}, true},
		{&movenative.Failure{Code: "parent_replaced", Internal: true}, true},
		{context.DeadlineExceeded, true},
		{uncertain(), false},
		{errors.New("unclassified outcome"), false},
		{context.Canceled, true},
		{fmt.Errorf("before dispatch: %w", context.DeadlineExceeded), true},
		{errors.Join(uncertain(), context.Canceled), false},
		{errors.Join(uncertain(), context.DeadlineExceeded), false},
		{fmt.Errorf("swap: %w", errors.Join(context.Canceled, uncertain())), false},
		{errors.Join(&movenative.Failure{Code: "fence_refused"}, context.Canceled), true},
		{&movenative.Failure{Code: "exchange_uncertain", Uncertain: true, Internal: true}, false},
		{&movenative.Failure{Code: "destination_exists"}, true},
	} {
		if got := installdomain.KnownNoEffect(outcome(tc.err)); got != tc.want {
			t.Fatalf("%v: known no-effect=%t, want %t", tc.err, got, tc.want)
		}
	}
	if outcome(nil) != (installdomain.MoveOutcome{}) {
		t.Fatal("no error has outcome facts")
	}
}

// The staged files were written moments ago and nothing has flushed them. A
// power loss after the rename must not leave the slot with an app of empty
// files, so every one of them reaches the disk before the move is prepared.
func TestStagedTreeReachesTheDiskBeforeTheMove(t *testing.T) {
	files, evidence, staged, _ := placementFixture(t)
	deep := filepath.Join(staged, "Contents", "MacOS")
	if err := os.MkdirAll(deep, 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(deep, "Farol")
	if err := os.WriteFile(binary, []byte("bytes"), 0500); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("Farol", filepath.Join(deep, "alias")); err != nil {
		t.Fatal(err)
	}
	flushed := map[string]bool{}
	var broken error
	files.flush = func(file *os.File) error {
		flushed[file.Name()] = true
		return broken
	}
	prepare := func() error {
		opened, err := files.OpenPlacement(evidence, staged)
		if err != nil {
			t.Fatal(err)
		}
		defer opened.Close()
		parent, _ := opened.ParentIdentity()
		stage, _ := opened.StageIdentity()
		apps, _ := opened.ApplicationsIdentity()
		_, err = opened.Prepare(parent, stage, apps, time.Now().Add(time.Minute), func(context.Context) error { return nil })
		return err
	}
	// The command writes the tree out before the swap's limit starts.
	if err := files.WriteAhead(staged, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{staged, filepath.Join(staged, "Contents"), deep, binary} {
		if !flushed[path] {
			t.Errorf("%s was not written ahead: %v", path, flushed)
		}
	}
	if flushed[filepath.Join(deep, "alias")] {
		t.Error("a link was opened through ahead of the swap")
	}
	clear(flushed)
	// Outside darwin there is no rename to prepare; the flush still precedes it.
	_ = prepare()
	for _, path := range []string{evidence, staged, filepath.Join(staged, "Contents"), deep, binary} {
		if !flushed[path] {
			t.Errorf("%s was not flushed: %v", path, flushed)
		}
	}
	if flushed[filepath.Join(deep, "alias")] {
		t.Error("a link was opened through")
	}
	broken = errors.New("disk")
	if err := prepare(); !errors.Is(err, broken) {
		t.Fatalf("move prepared over an unflushed stage: %v", err)
	}
	// A failed write may be told only once: a later flush of the same file
	// succeeds, so the first answer is the one to report.
	once := errors.New("told once")
	files.flush = func(*os.File) error {
		err := once
		once = nil
		return err
	}
	if err := files.WriteAhead(staged, time.Now().Add(time.Minute)); err == nil || err.Error() != "told once" {
		t.Fatalf("write ahead = %v", err)
	}
	// A disk too slow for the limit of its own ends between two files.
	clear(flushed)
	files.flush = func(file *os.File) error {
		flushed[file.Name()] = true
		return nil
	}
	if err := files.WriteAhead(staged, time.Now()); !errors.Is(err, context.DeadlineExceeded) || len(flushed) != 0 {
		t.Fatalf("write ahead past its limit = %v, flushed %v", err, flushed)
	}
	// Nothing to write is the swap's to refuse, under its own code.
	if err := files.WriteAhead(filepath.Join(evidence, "absent"), time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("absent stage: %v", err)
	}
}
