package install

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
	"golang.org/x/sys/unix"
)

var exitedHelper = Profile{exited: func(context.Context, int) bool { return true }}

func profileFixture(t *testing.T) (string, string, installdomain.Manifest, installdomain.Operation) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "profile")
	app := filepath.Join(root, "Farol.app")
	operation := installdomain.Operation{
		ID:     strings.Repeat("a", 32),
		Source: installdomain.Build{Digest: strings.Repeat("b", 64), Version: "0.5.18", BuildID: strings.Repeat("c", 64)},
		Target: installdomain.Build{Digest: strings.Repeat("d", 64), Version: "0.5.19", BuildID: strings.Repeat("e", 64)},
	}
	for _, directory := range []string{profile, filepath.Join(profile, "installed-updates"), filepath.Join(profile, "installed-updates", operation.ID)} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(profile, "farol-state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "promotion.lease"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	start := "Sun Nov  8 00:08:35 2026"
	saved := installdomain.Saved{Schema: "farol.ready-update/1", Handle: "retained-update-handle", ObservedAt: "2026-11-08T00:08:35.000Z", Phase: "completed", RunningBuildID: operation.Target.BuildID, Operation: operation}
	saved.Manifest = installdomain.SavedManifest{
		Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: "stable", Product: "Farol",
		BundleID: "io.github.legrch.farol", Version: operation.Target.Version, BuildVersion: "75",
		SourceCommit: strings.Repeat("2", 40), SourceTreeDigest: strings.Repeat("3", 64),
		BuildID: operation.Target.BuildID, ArtifactSha256: operation.Target.Digest,
		ArchiveSha256: strings.Repeat("4", 64), ArchiveName: "Farol-0.5.19-darwin-arm64.zip",
		ArchiveSize: 1024, Platform: "darwin", Arch: "arm64", Signing: "unsigned",
	}
	saved.Helper = &installdomain.Helper{PID: 2147483647, ProcessStart: &start}
	writeJSON := func(name string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	updates := filepath.Join(profile, "installed-updates")
	writeJSON(filepath.Join(updates, "last-update.json"), saved)
	writeJSON(filepath.Join(updates, operation.ID, "journal.json"), installdomain.Journal{
		Schema: "farol.installed-update-journal/1", Phase: "completed", OperationID: operation.ID,
		Source: operation.Source, Target: operation.Target,
	})
	binding := fmt.Sprintf("{\"installLocation\":\"shared\",\"operationId\":\"%s\",\"schema\":\"farol.installed-operation-slot/1\",\"source\":{\"buildId\":\"%s\",\"digest\":\"%s\",\"version\":\"%s\"},\"target\":{\"buildId\":\"%s\",\"digest\":\"%s\",\"version\":\"%s\"}}\n",
		operation.ID, operation.Source.BuildID, operation.Source.Digest, operation.Source.Version,
		operation.Target.BuildID, operation.Target.Digest, operation.Target.Version)
	if err := os.WriteFile(filepath.Join(updates, operation.ID, "slot-binding.json"), []byte(binding), 0600); err != nil {
		t.Fatal(err)
	}
	return profile, app, installdomain.Manifest{Version: "0.5.20", BuildVersion: "76", ArtifactSha256: strings.Repeat("f", 64), BuildID: strings.Repeat("1", 64)}, operation
}

// recheck is the fence's profile check: the same state again.
func recheck(ctx context.Context, p Profile, profile, app string, candidate installdomain.Manifest, original installdomain.ProfileState) error {
	current, err := p.Inspect(ctx, profile, app, candidate)
	if err != nil || current != original {
		return installdomain.New(installdomain.FreshStateUnconfirmed)
	}
	return nil
}

func TestEmptySlotRequiresConfirmedProfileAndNoSidecars(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profile")
	app := filepath.Join(root, "Farol.app")
	candidate := installdomain.Manifest{Version: "0.5.20", BuildVersion: "76"}
	state, err := exitedHelper.Inspect(context.Background(), profile, app, candidate)
	if err != nil || !state.Fresh {
		t.Fatal(err)
	}
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); err == nil {
		t.Fatal("unconfirmed existing profile admitted")
	}
	if err := os.Remove(profile); err != nil {
		t.Fatal(err)
	}
	for _, sidecar := range []string{app + ".receipt.json", app + ".repair.json", filepath.Join(root, ".farol-closed-repair.json")} {
		if err := os.WriteFile(sidecar, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); code(err) != "INSTALL_FRESH_STATE_UNCONFIRMED" {
			t.Fatalf("empty slot with %s admitted: %v", sidecar, err)
		}
		if err := os.Remove(sidecar); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetainedCompletedProfile(t *testing.T) {
	profile, app, candidate, operation := profileFixture(t)
	state, err := exitedHelper.Inspect(context.Background(), profile, app, candidate)
	if err != nil || state.Fresh {
		t.Fatalf("completed retained profile refused: %v", err)
	}
	if err := recheck(context.Background(), exitedHelper, profile, app, candidate, state); err != nil {
		t.Fatal(err)
	}
	same := installdomain.Manifest{Version: operation.Target.Version, BuildVersion: "75", BuildID: operation.Target.BuildID, ArtifactSha256: operation.Target.Digest}
	if _, err := exitedHelper.Inspect(context.Background(), profile, app, same); err != nil {
		t.Fatalf("same verified build refused: %v", err)
	}
	for _, changed := range []installdomain.Manifest{
		{Version: "0.5.18", BuildVersion: "76"},
		{Version: "0.5.20", BuildVersion: "75"},
		{Version: operation.Target.Version, BuildVersion: "75", BuildID: candidate.BuildID, ArtifactSha256: operation.Target.Digest},
	} {
		if _, err := exitedHelper.Inspect(context.Background(), profile, app, changed); err == nil {
			t.Fatalf("incompatible build admitted: %+v", changed)
		}
	}
	for _, name := range []string{"ready.json", "restore-pending.json", "download-pending.json", "package-cleanup-pending.json"} {
		path := filepath.Join(profile, "installed-updates", name)
		if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := recheck(context.Background(), exitedHelper, profile, app, candidate, state); err == nil {
			t.Fatalf("new pending %s admitted at final fence", name)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetainedProfileRejectsChangedEvidence(t *testing.T) {
	for _, name := range []string{"last-update.json", "journal.json", "slot-binding.json"} {
		t.Run(name, func(t *testing.T) {
			profile, app, candidate, operation := profileFixture(t)
			state, err := exitedHelper.Inspect(context.Background(), profile, app, candidate)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(profile, "installed-updates", name)
			if name != "last-update.json" {
				path = filepath.Join(profile, "installed-updates", operation.ID, name)
			}
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := recheck(context.Background(), exitedHelper, profile, app, candidate, state); err == nil {
				t.Fatal("changed retained evidence admitted")
			}
		})
	}
}

func TestRejectsStartupIncompatibleRetainedRecords(t *testing.T) {
	cases := []struct {
		name, file string
		mutate     func(map[string]any)
	}{
		{"missing handle", "last-update.json", func(value map[string]any) { delete(value, "handle") }},
		{"missing observedAt", "last-update.json", func(value map[string]any) { delete(value, "observedAt") }},
		{"manifest provenance", "last-update.json", func(value map[string]any) { delete(value["manifest"].(map[string]any), "sourceCommit") }},
		{"manifest unknown field", "last-update.json", func(value map[string]any) { value["manifest"].(map[string]any)["unexpected"] = true }},
		{"helper identity", "last-update.json", func(value map[string]any) { delete(value["helper"].(map[string]any), "processStart") }},
		{"journal unknown field", "journal.json", func(value map[string]any) { value["unexpected"] = true }},
		{"operation build unknown field", "journal.json", func(value map[string]any) { value["source"].(map[string]any)["unexpected"] = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile, app, candidate, operation := profileFixture(t)
			path := filepath.Join(profile, "installed-updates", tc.file)
			if tc.file == "journal.json" {
				path = filepath.Join(profile, "installed-updates", operation.ID, tc.file)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			if err := json.Unmarshal(data, &value); err != nil {
				t.Fatal(err)
			}
			tc.mutate(value)
			data, err = json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); err == nil {
				t.Fatal("startup-incompatible profile admitted")
			}
		})
	}
}

func TestReplacementMarkerAndLease(t *testing.T) {
	profile, app, candidate, _ := profileFixture(t)
	acquired, err := Profile{}.Acquire(profile)
	if err != nil || acquired == nil {
		t.Fatalf("completed profile lease unavailable: %v", err)
	}
	held := acquired.(*lease)
	defer held.Close()
	other, err := os.OpenFile(held.path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
		t.Fatal("second holder acquired the installer-held promotion lease")
	}
	state, err := exitedHelper.Inspect(context.Background(), profile, app, candidate)
	if err != nil {
		t.Fatalf("completed profile refused without replacement marker: %v", err)
	}
	marker := filepath.Join(profile, "farol-state", "installed-replacement.pending")
	if err := os.WriteFile(marker, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); err == nil {
		t.Fatal("unfinished replacement admitted")
	}
	if err := recheck(context.Background(), exitedHelper, profile, app, candidate, state); err == nil {
		t.Fatal("unfinished replacement admitted at placement fence")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatalf("promotion lease remained held after close: %v", err)
	}
}

func TestRetainedAdoptionRecord(t *testing.T) {
	profile, app, candidate, _ := profileFixture(t)
	root := filepath.Join(profile, "installed-updates")
	savedBytes, err := os.ReadFile(filepath.Join(root, "last-update.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(savedBytes, &saved); err != nil {
		t.Fatal(err)
	}
	adopted := map[string]any{
		"schema": "farol.adopted-baseline/1", "slot": "/Applications/Farol.app",
		"userData": profile, "adoptedAt": "2026-11-08T00:08:35.000Z",
		"manifest": saved["manifest"],
	}
	file := filepath.Join(root, "adopted-baseline.json")
	write := func() {
		t.Helper()
		data, err := json.Marshal(adopted)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	state, err := exitedHelper.Inspect(context.Background(), profile, app, candidate)
	if err != nil {
		t.Fatalf("valid superseded adoption record refused: %v", err)
	}
	originalManifest := adopted["manifest"]
	newerManifest := make(map[string]any)
	for key, value := range originalManifest.(map[string]any) {
		newerManifest[key] = value
	}
	newerManifest["version"] = "0.5.21"
	newerManifest["buildVersion"] = "77"
	newerManifest["archiveName"] = "Farol-0.5.21-darwin-arm64.zip"
	adopted["manifest"] = newerManifest
	write()
	if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); err == nil {
		t.Fatal("candidate older than adopted baseline admitted")
	}
	adopted["manifest"] = originalManifest
	adopted["adoptedAt"] = "changed"
	write()
	if err := recheck(context.Background(), exitedHelper, profile, app, candidate, state); err == nil {
		t.Fatal("changed adoption record admitted at final fence")
	}
	adopted["slot"] = "/tmp/foreign.app"
	write()
	if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); err == nil {
		t.Fatal("foreign adoption record admitted")
	}
}

func TestRejectsLinkedRetainedEvidence(t *testing.T) {
	for _, name := range []string{"last-update.json", "journal.json", "slot-binding.json"} {
		t.Run(name, func(t *testing.T) {
			profile, app, candidate, operation := profileFixture(t)
			file := filepath.Join(profile, "installed-updates", name)
			if name != "last-update.json" {
				file = filepath.Join(profile, "installed-updates", operation.ID, name)
			}
			if err := os.Link(file, filepath.Join(t.TempDir(), "second-link")); err != nil {
				t.Fatal(err)
			}
			if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); err == nil {
				t.Fatal("hard-linked retained record admitted")
			}
		})
	}
}

func TestRejectsRedirectedProfileAncestor(t *testing.T) {
	profile, app, candidate, _ := profileFixture(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Dir(profile), alias); err != nil {
		t.Fatal(err)
	}
	redirected := filepath.Join(alias, filepath.Base(profile))
	if _, err := exitedHelper.Inspect(context.Background(), redirected, app, candidate); err == nil {
		t.Fatal("redirected profile ancestor admitted")
	}
}

// The helper is observed only after the receipt is admitted, with its PID.
func TestRetainedProfileRejectsLiveHelper(t *testing.T) {
	profile, app, candidate, _ := profileFixture(t)
	var observed []int
	live := Profile{exited: func(_ context.Context, pid int) bool { observed = append(observed, pid); return false }}
	if _, err := live.Inspect(context.Background(), profile, app, candidate); code(err) != "INSTALL_FRESH_STATE_UNCONFIRMED" || len(observed) != 1 || observed[0] != 2147483647 {
		t.Fatalf("live helper: %v, observed %v", err, observed)
	}
	if err := os.WriteFile(filepath.Join(profile, "installed-updates", "last-update.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := live.Inspect(context.Background(), profile, app, candidate); err == nil || len(observed) != 1 {
		t.Fatalf("helper observed for an invalid receipt: %v", observed)
	}
	if helperExited(context.Background(), 1) || helperExited(context.Background(), 0) {
		t.Fatal("a reserved PID was reported exited")
	}
}

func TestProfileRefusalsAreExact(t *testing.T) {
	const want = "INSTALL_FRESH_STATE_UNCONFIRMED"
	absent := filepath.Join(t.TempDir(), "profile")
	if held, err := (Profile{}).Acquire(absent); held != nil || err != nil {
		t.Fatalf("absent profile lease = %v, %v", held, err)
	}
	bare := filepath.Join(t.TempDir(), "profile")
	if err := os.Mkdir(bare, 0700); err != nil {
		t.Fatal(err)
	}
	if held, err := (Profile{}).Acquire(bare); held != nil || code(err) != want {
		t.Fatalf("profile without lease = %v, %v", held, err)
	}
	profile, app, candidate, _ := profileFixture(t)
	acquired, err := Profile{}.Acquire(profile)
	if err != nil || acquired == nil {
		t.Fatalf("lease: %v", err)
	}
	held := acquired.(*lease)
	defer held.Close()
	if err := held.Recheck(); err != nil {
		t.Fatalf("held lease recheck: %v", err)
	}
	if second, err := (Profile{}).Acquire(profile); second != nil || code(err) != want {
		t.Fatalf("second lease = %v, %v", second, err)
	}
	state, err := exitedHelper.Inspect(context.Background(), profile, app, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(held.path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(held.path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := held.Recheck(); code(err) != want {
		t.Fatalf("replaced lease recheck: %v", err)
	}
	if err := os.WriteFile(app+".repair.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := exitedHelper.Inspect(context.Background(), profile, app, candidate); code(err) != want {
		t.Fatalf("repair sidecar: %v", err)
	}
	if err := recheck(context.Background(), exitedHelper, profile, app, candidate, state); code(err) != want {
		t.Fatalf("repair sidecar at the fence: %v", err)
	}
}

// A first start makes installed-updates before it can refuse a damaged
// placement. Empty, it proves no update ever ran there, so the app may be
// placed again; anything in it, or a quarantined predecessor beside it, still
// refuses.
func TestEmptyUpdatesDirectoryAdmitsAFreshInstall(t *testing.T) {
	ctx := context.Background()
	_, _, candidate, _ := profileFixture(t)
	for _, withState := range []bool{false, true} {
		for _, spoil := range []string{"installed-updates/preferences.json", "installed-updates-quarantine-" + strings.Repeat("a", 32)} {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			profile := filepath.Join(root, "profile")
			app := filepath.Join(root, "Farol.app")
			directories := []string{profile, filepath.Join(profile, "installed-updates")}
			if withState {
				directories = append(directories, filepath.Join(profile, "farol-state"))
			}
			for _, directory := range directories {
				if err := os.Mkdir(directory, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if withState {
				if err := os.WriteFile(filepath.Join(profile, "farol-state", "promotion.lease"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			lease, err := exitedHelper.Acquire(profile)
			if err != nil || (lease != nil) != withState {
				t.Fatalf("state=%t lease=%v error=%v", withState, lease, err)
			}
			if lease != nil {
				defer lease.Close()
			}
			first, err := exitedHelper.Inspect(ctx, profile, app, candidate)
			if err != nil {
				t.Fatalf("state=%t: empty installed-updates refused: %v", withState, err)
			}
			if err := recheck(ctx, exitedHelper, profile, app, candidate, first); err != nil {
				t.Fatalf("state=%t: unchanged profile refused at the fence: %v", withState, err)
			}
			if err := os.WriteFile(filepath.Join(profile, spoil), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := exitedHelper.Inspect(ctx, profile, app, candidate); err == nil {
				t.Fatalf("state=%t: admitted beside %s", withState, spoil)
			}
			if !withState {
				if _, err := exitedHelper.Acquire(profile); err == nil {
					t.Fatalf("absent state admitted beside %s", spoil)
				}
			}
		}
	}
}

// A first start on a full disk leaves only the copy it was making of its own
// image. That is a cache, not evidence that an update ran.
func TestExecutionCacheAloneAdmitsAFreshInstall(t *testing.T) {
	ctx := context.Background()
	_, _, candidate, _ := profileFixture(t)
	for _, shape := range []string{"directory", "file", "link", "another entry"} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		profile := filepath.Join(root, "profile")
		app := filepath.Join(root, "Farol.app")
		updates := filepath.Join(profile, "installed-updates")
		cache := filepath.Join(updates, "installed-execution")
		for _, directory := range []string{profile, updates} {
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
		}
		empty, err := exitedHelper.Inspect(ctx, profile, app, candidate)
		if err != nil {
			t.Fatal(err)
		}
		switch shape {
		case "file":
			err = os.WriteFile(cache, nil, 0600)
		case "link":
			err = os.Symlink(t.TempDir(), cache)
		default:
			err = os.MkdirAll(filepath.Join(cache, ".capture-1-00000000-0000-0000-0000-000000000000"), 0700)
		}
		if err == nil && shape == "another entry" {
			err = os.WriteFile(filepath.Join(updates, "preferences.json"), nil, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
		_, err = exitedHelper.Inspect(ctx, profile, app, candidate)
		if (err == nil) != (shape == "directory") {
			t.Fatalf("%s: inspected with %v", shape, err)
		}
		lease, err := exitedHelper.Acquire(profile)
		if (err == nil) != (shape == "directory") || lease != nil {
			t.Fatalf("%s: lease=%v error=%v", shape, lease, err)
		}
		if shape == "directory" {
			if err := recheck(ctx, exitedHelper, profile, app, candidate, empty); err == nil {
				t.Fatal("the cache appearing did not change the observed profile")
			}
		}
	}
}

// signedCases is the rows of the table that the desktop reads too, for this profile.
func signedCases(t *testing.T, profile, app string) map[string][2]string {
	t.Helper()
	data, err := os.ReadFile("../../../../../../../tests/fixtures/release-signed-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Records []struct{ Name, Baseline, Publisher string }
	}
	if err := json.Unmarshal(data, &table); err != nil {
		t.Fatal(err)
	}
	here := strings.NewReplacer("<slot>", app, "<profile>", profile, "<bundle>", signature.BundleID)
	rows := map[string][2]string{}
	for _, row := range table.Records {
		rows[row.Name] = [2]string{here.Replace(row.Baseline), here.Replace(row.Publisher)}
	}
	return rows
}

// The profile of a signed copy is followed by its publisher alone, and what is
// refused leaves every byte as it was.
func TestTheProfileOfASignedCopy(t *testing.T) {
	next := installdomain.Manifest{TeamID: "TESTTEAM00", Version: "1.0.1", BuildVersion: "101", BuildID: strings.Repeat("3", 64), ArtifactSha256: strings.Repeat("4", 64)}
	unsigned, passed := next, next
	unsigned.TeamID, passed.BuildVersion = "", "100"
	pin := signature.Of("TESTTEAM00")
	for _, tc := range []struct {
		name, records string
		pin           signature.Pin
		next          installdomain.Manifest
		admitted      bool
	}{
		{"a newer signed one", "both records", pin, next, true},
		{"a newer signed one after the baseline alone", "the signed baseline alone", pin, next, true},
		{"no newer one", "both records", pin, passed, false},
		{"an unsigned one", "both records", signature.Pin{}, unsigned, false},
		{"an unsigned one in a signed build", "both records", pin, unsigned, false},
		{"a signed one for a build without a publisher", "both records", signature.Pin{}, next, false},
		{"another build's publisher", "both records", signature.Of("OTHERTEAM0"), next, false},
		{"another slot", "baseline: another slot", pin, next, false},
		{"another profile", "publisher: another profile", pin, next, false},
		{"a record that is cut", "baseline: cut", pin, next, false},
		{"an unsigned one after the publisher alone", "the publisher alone", signature.Pin{}, unsigned, false},
		{"an unsigned one with no record", "no record", signature.Pin{}, unsigned, true},
		{"an unsigned one over a baseline that is cut", "baseline: cut, and no publisher", signature.Pin{}, unsigned, false},
		{"an unsigned one over a baseline that is no object", "baseline: an array", signature.Pin{}, unsigned, false},
		{"a signed one over a baseline that is cut", "baseline: cut, and no publisher", pin, next, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile, app, _, _ := profileFixture(t)
			root := filepath.Join(profile, "installed-updates")
			row, ok := signedCases(t, profile, app)[tc.records]
			if !ok {
				t.Fatal("no such row")
			}
			for index, name := range []string{installdomain.BaselineFile, installdomain.PublisherFile} {
				if row[index] == "" {
					continue
				}
				if err := os.WriteFile(filepath.Join(root, name), []byte(row[index]), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := profileBytes(t, profile)
			p := exitedHelper
			p.Pin = tc.pin
			if _, err := p.Inspect(t.Context(), profile, app, tc.next); (err == nil) != tc.admitted {
				t.Errorf("error = %v", err)
			}
			if !maps.Equal(before, profileBytes(t, profile)) {
				t.Error("the profile was changed")
			}
		})
	}
}

func profileBytes(t *testing.T, profile string) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(profile, func(name string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(name)
		all[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}
