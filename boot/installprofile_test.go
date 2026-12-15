package boot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

var exitedInstallHelper = func(context.Context, int) bool { return true }

func installProfileFixture(t *testing.T) (string, string, installReleaseManifest, installOperation) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "profile")
	app := filepath.Join(root, "Farol.app")
	operation := installOperation{
		ID:     strings.Repeat("a", 32),
		Source: installBuild{Digest: strings.Repeat("b", 64), Version: "0.5.18", BuildID: strings.Repeat("c", 64)},
		Target: installBuild{Digest: strings.Repeat("d", 64), Version: "0.5.19", BuildID: strings.Repeat("e", 64)},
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
	saved := installSavedUpdate{Schema: "farol.ready-update/1", Handle: "retained-update-handle", ObservedAt: "2026-11-08T00:08:35.000Z", Phase: "completed", RunningBuildID: operation.Target.BuildID, Operation: operation}
	saved.Manifest.Schema = "farol.github-release/1"
	saved.Manifest.Repository = "legrch/farol"
	saved.Manifest.Channel = "stable"
	saved.Manifest.Product = "Farol"
	saved.Manifest.BundleID = "io.github.legrch.farol"
	saved.Manifest.Version = operation.Target.Version
	saved.Manifest.BuildVersion = "75"
	saved.Manifest.SourceCommit = strings.Repeat("2", 40)
	saved.Manifest.SourceTreeDigest = strings.Repeat("3", 64)
	saved.Manifest.BuildID = operation.Target.BuildID
	saved.Manifest.ArtifactSha256 = operation.Target.Digest
	saved.Manifest.ArchiveSha256 = strings.Repeat("4", 64)
	saved.Manifest.ArchiveName = "Farol-0.5.19-darwin-arm64.zip"
	saved.Manifest.ArchiveSize = 1024
	saved.Manifest.Platform = "darwin"
	saved.Manifest.Arch = "arm64"
	saved.Manifest.Signing = "unsigned"
	saved.Helper = &struct {
		PID          int     `json:"pid"`
		ProcessStart *string `json:"processStart"`
	}{2147483647, &start}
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
	writeJSON(filepath.Join(updates, operation.ID, "journal.json"), installJournal{
		Schema: "farol.installed-update-journal/1", Phase: "completed", OperationID: operation.ID,
		Source: operation.Source, Target: operation.Target,
	})
	binding := fmt.Sprintf("{\"installLocation\":\"shared\",\"operationId\":\"%s\",\"schema\":\"farol.installed-operation-slot/1\",\"source\":{\"buildId\":\"%s\",\"digest\":\"%s\",\"version\":\"%s\"},\"target\":{\"buildId\":\"%s\",\"digest\":\"%s\",\"version\":\"%s\"}}\n",
		operation.ID, operation.Source.BuildID, operation.Source.Digest, operation.Source.Version,
		operation.Target.BuildID, operation.Target.Digest, operation.Target.Version)
	if err := os.WriteFile(filepath.Join(updates, operation.ID, "slot-binding.json"), []byte(binding), 0600); err != nil {
		t.Fatal(err)
	}
	return profile, app, installReleaseManifest{Version: "0.5.20", BuildVersion: "76", ArtifactSha256: strings.Repeat("f", 64), BuildID: strings.Repeat("1", 64)}, operation
}

func TestInstallReleaseRetainedCompletedProfile(t *testing.T) {
	profile, app, candidate, operation := installProfileFixture(t)
	state, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper)
	if err != nil || state.fresh {
		t.Fatalf("completed retained profile refused: %v", err)
	}
	if err := recheckInstallProfileWithHelper(context.Background(), profile, app, candidate, state, exitedInstallHelper); err != nil {
		t.Fatal(err)
	}
	same := installReleaseManifest{Version: operation.Target.Version, BuildVersion: "75", BuildID: operation.Target.BuildID, ArtifactSha256: operation.Target.Digest}
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, same, exitedInstallHelper); err != nil {
		t.Fatalf("same verified build refused: %v", err)
	}
	for _, changed := range []installReleaseManifest{
		{Version: "0.5.18", BuildVersion: "76"},
		{Version: "0.5.20", BuildVersion: "75"},
		{Version: operation.Target.Version, BuildVersion: "75", BuildID: candidate.BuildID, ArtifactSha256: operation.Target.Digest},
	} {
		if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, changed, exitedInstallHelper); err == nil {
			t.Fatalf("incompatible build admitted: %+v", changed)
		}
	}
	if err := os.WriteFile(filepath.Join(profile, "installed-updates", "ready.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := recheckInstallProfileWithHelper(context.Background(), profile, app, candidate, state, exitedInstallHelper); err == nil {
		t.Fatal("new pending update admitted at final fence")
	}
}

func TestInstallReleaseRetainedProfileRejectsChangedEvidence(t *testing.T) {
	for _, name := range []string{"last-update.json", "journal.json", "slot-binding.json"} {
		t.Run(name, func(t *testing.T) {
			profile, app, candidate, operation := installProfileFixture(t)
			state, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper)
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
			if err := recheckInstallProfileWithHelper(context.Background(), profile, app, candidate, state, exitedInstallHelper); err == nil {
				t.Fatal("changed retained evidence admitted")
			}
		})
	}
}

func TestInstallReleaseRejectsStartupIncompatibleRetainedRecords(t *testing.T) {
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
			profile, app, candidate, operation := installProfileFixture(t)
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
			if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil {
				t.Fatal("startup-incompatible profile admitted")
			}
		})
	}
}

func TestInstallReleaseReplacementMarkerAndLease(t *testing.T) {
	profile, app, candidate, _ := installProfileFixture(t)
	lease, err := acquireInstallProfileLease(profile)
	if err != nil || lease == nil {
		t.Fatalf("completed profile lease unavailable: %v", err)
	}
	defer lease.file.Close()
	other, err := os.OpenFile(lease.path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
		t.Fatal("second holder acquired the installer-held promotion lease")
	}
	state, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper)
	if err != nil {
		t.Fatalf("completed profile refused without replacement marker: %v", err)
	}
	marker := filepath.Join(profile, "farol-state", "installed-replacement.pending")
	if err := os.WriteFile(marker, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil {
		t.Fatal("unfinished replacement admitted")
	}
	if err := recheckInstallProfileWithHelper(context.Background(), profile, app, candidate, state, exitedInstallHelper); err == nil {
		t.Fatal("unfinished replacement admitted at placement fence")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := lease.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatalf("promotion lease remained held after close: %v", err)
	}
}

func TestInstallReleaseRetainedAdoptionRecord(t *testing.T) {
	profile, app, candidate, _ := installProfileFixture(t)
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
	state, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper)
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
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil {
		t.Fatal("candidate older than adopted baseline admitted")
	}
	newerManifest["version"] = candidate.Version
	newerManifest["buildVersion"] = candidate.BuildVersion
	newerManifest["archiveName"] = "Farol-" + candidate.Version + "-darwin-arm64.zip"
	write()
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil {
		t.Fatal("different build at adopted baseline version admitted")
	}
	adopted["manifest"] = originalManifest
	adopted["adoptedAt"] = "changed"
	write()
	if err := recheckInstallProfileWithHelper(context.Background(), profile, app, candidate, state, exitedInstallHelper); err == nil {
		t.Fatal("changed adoption record admitted at final fence")
	}
	adopted["slot"] = "/tmp/foreign.app"
	write()
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil {
		t.Fatal("foreign adoption record admitted")
	}
	adopted["slot"] = "/Applications/Farol.app"
	delete(adopted["manifest"].(map[string]any), "sourceCommit")
	write()
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil {
		t.Fatal("malformed adoption manifest admitted")
	}
}

func TestInstallReleaseRejectsLinkedRetainedEvidence(t *testing.T) {
	for _, name := range []string{"last-update.json", "journal.json", "slot-binding.json"} {
		t.Run(name, func(t *testing.T) {
			profile, app, candidate, operation := installProfileFixture(t)
			file := filepath.Join(profile, "installed-updates", name)
			if name != "last-update.json" {
				file = filepath.Join(profile, "installed-updates", operation.ID, name)
			}
			if err := os.Link(file, filepath.Join(t.TempDir(), "second-link")); err != nil {
				t.Fatal(err)
			}
			if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil {
				t.Fatal("hard-linked retained record admitted")
			}
		})
	}
}

func TestInstallReleaseRejectsRedirectedProfileAncestor(t *testing.T) {
	profile, app, candidate, _ := installProfileFixture(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Dir(profile), alias); err != nil {
		t.Fatal(err)
	}
	redirected := filepath.Join(alias, filepath.Base(profile))
	if _, err := inspectInstallProfileWithHelper(context.Background(), redirected, app, candidate, exitedInstallHelper); err == nil {
		t.Fatal("redirected profile ancestor admitted")
	}
}

func TestInstallReleaseRetainedProfileRejectsLiveHelper(t *testing.T) {
	profile, app, candidate, _ := installProfileFixture(t)
	file := filepath.Join(profile, "installed-updates", "last-update.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var saved installSavedUpdate
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	saved.Helper.PID = os.Getpid()
	data, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, func(context.Context, int) bool { return false }); err == nil {
		t.Fatal("live helper admitted")
	}
}

func TestInstallReleaseManifestRequiresStableBuildVersion(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "farol-release.json")
	valid := map[string]any{
		"schema": "farol.github-release/1", "repository": "legrch/farol",
		"version": "0.5.20", "buildVersion": "76", "channel": "stable",
		"platform": "darwin", "arch": "arm64",
		"artifactSha256": strings.Repeat("a", 64), "buildId": strings.Repeat("b", 64),
	}
	check := func(want bool) {
		t.Helper()
		data, err := json.Marshal(valid)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		_, err = readInstallManifest(file)
		if (err == nil) != want {
			t.Fatalf("manifest admission=%v, want %t", err, want)
		}
	}
	check(true)
	delete(valid, "buildVersion")
	check(false)
	valid["buildVersion"] = "1000000000"
	check(false)
	valid["buildVersion"] = "76"
	valid["channel"] = "owner-beta"
	check(false)
}

func TestInstallReleaseProfileRefusalsAreExact(t *testing.T) {
	const want = "INSTALL_FRESH_STATE_UNCONFIRMED"
	absent := filepath.Join(t.TempDir(), "profile")
	if lease, err := acquireInstallProfileLease(absent); lease != nil || err != nil {
		t.Fatalf("absent profile lease = %v, %v", lease, err)
	}
	var none *installProfileLease
	if err := none.recheck(); err != nil {
		t.Fatalf("absent lease recheck: %v", err)
	}
	bare := filepath.Join(t.TempDir(), "profile")
	if err := os.Mkdir(bare, 0700); err != nil {
		t.Fatal(err)
	}
	if lease, err := acquireInstallProfileLease(bare); lease != nil || err == nil || err.Error() != want {
		t.Fatalf("profile without lease = %v, %v", lease, err)
	}
	profile, app, candidate, _ := installProfileFixture(t)
	lease, err := acquireInstallProfileLease(profile)
	if err != nil || lease == nil {
		t.Fatalf("lease: %v", err)
	}
	defer lease.file.Close()
	if err := lease.recheck(); err != nil {
		t.Fatalf("held lease recheck: %v", err)
	}
	if second, err := acquireInstallProfileLease(profile); second != nil || err == nil || err.Error() != want {
		t.Fatalf("second lease = %v, %v", second, err)
	}
	state, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lease.path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lease.path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := lease.recheck(); err == nil || err.Error() != want {
		t.Fatalf("replaced lease recheck: %v", err)
	}
	if err := os.WriteFile(app+".repair.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectInstallProfileWithHelper(context.Background(), profile, app, candidate, exitedInstallHelper); err == nil || err.Error() != want {
		t.Fatalf("repair sidecar: %v", err)
	}
	if err := recheckInstallProfileWithHelper(context.Background(), profile, app, candidate, state, exitedInstallHelper); err == nil || err.Error() != want {
		t.Fatalf("repair sidecar at the fence: %v", err)
	}
}
