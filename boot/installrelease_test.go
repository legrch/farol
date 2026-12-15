package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/modules/release/infra/native/installmove"
)

func TestInstallReleaseRunRejectsMalformedInvocation(t *testing.T) {
	for _, args := range [][]string{
		{"run-install-release-swap"},
		{"run-install-release-swap", "--installed", "/tmp/Farol.app"},
		{"run-install-release-swap", "--installed", "/Applications/Farol.app", "--evidence", "/tmp/a", "--staged-app", "/tmp/b/staged.app", "--manifest", "/tmp/a/farol-release.json"},
	} {
		var output, diag bytes.Buffer
		if code := Run(args, nil, nopWriteCloser{&output}, &diag); code != 2 || output.Len() != 0 || !strings.Contains(diag.String(), "INSTALL_INPUT_INVALID") {
			t.Fatalf("invalid installation invocation accepted: %q code=%d output=%q diagnostic=%q", args, code, output.String(), diag.String())
		}
	}
}

func TestInstallReleasePendingCustodyBlocksRetry(t *testing.T) {
	dir := t.TempDir()
	for _, phase := range []string{"pending", "unknown", "completed", "refused"} {
		record := installReleaseRecord{Schema: "farol.bootstrap-install/1", ID: strings.Repeat("a", 32), Phase: phase}
		if err := writeInstallRecord(dir, record); err != nil {
			t.Fatal(err)
		}
		err := checkedInstallRecord(dir)
		if (err == nil) != (phase == "completed" || phase == "refused") {
			t.Fatalf("phase %s admission = %v", phase, err)
		}
	}
}

func TestInstallReleaseCompletedCustodyRetainsVerifiedManifest(t *testing.T) {
	dir := t.TempDir()
	manifest, err := json.Marshal(map[string]any{
		"schema": "farol.github-release/1", "repository": "legrch/farol",
		"channel": "stable", "product": "Farol", "bundleId": "io.github.legrch.farol",
		"version": "0.5.20", "buildVersion": "76", "sourceCommit": strings.Repeat("a", 40),
		"sourceTreeDigest": strings.Repeat("b", 64), "buildId": strings.Repeat("c", 64),
		"artifactSha256": strings.Repeat("d", 64), "archiveSha256": strings.Repeat("e", 64),
		"archiveName": "Farol-0.5.20-darwin-arm64.zip", "archiveSize": 1024,
		"platform": "darwin", "arch": "arm64", "signing": "unsigned",
		"notarized": false, "sourceDirty": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	record := installReleaseRecord{Schema: "farol.bootstrap-install/2", ID: strings.Repeat("f", 32), Phase: "pending", Version: "0.5.20", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64), Installed: "/Applications/Farol.app", Profile: "/Users/owner/Library/Application Support/io.github.legrch.farol", Manifest: manifest}
	if err := writeInstallRecord(dir, record); err != nil {
		t.Fatal(err)
	}
	if err := checkedInstallRecord(dir); err == nil {
		t.Fatal("pending installer custody admitted")
	}
	record.Phase = "completed"
	if err := writeInstallRecord(dir, record); err != nil {
		t.Fatal(err)
	}
	if err := checkedInstallRecord(dir); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "current.json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded installReleaseRecord
	if json.Unmarshal(stored, &decoded) != nil || !bytes.Equal(decoded.Manifest, manifest) {
		t.Fatal("verified manifest changed in durable installer custody")
	}
	decoded.Digest = strings.Repeat("0", 64)
	if err := writeInstallRecord(dir, decoded); err != nil {
		t.Fatal(err)
	}
	if err := checkedInstallRecord(dir); err == nil {
		t.Fatal("contradictory completed installer custody admitted")
	}
}

func TestInstallReleaseManifestBindsStagedBuildSource(t *testing.T) {
	stage := t.TempDir()
	dir := filepath.Join(stage, "Contents", "Resources", "app")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "build-identity.json")
	values := map[string]string{
		"version": "0.5.20", "buildVersion": "76", "buildId": strings.Repeat("a", 64),
		"sourceCommit": strings.Repeat("b", 40), "sourceTreeDigest": strings.Repeat("c", 64),
	}
	build := map[string]any{
		"version": values["version"], "buildVersion": values["buildVersion"],
		"buildId": values["buildId"], "sourceCommit": values["sourceCommit"],
		"sourceTreeDigest": values["sourceTreeDigest"], "updateChannel": "github-stable",
		"sourceDirty": false,
	}
	write := func() {
		t.Helper()
		data, err := json.Marshal(build)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if !installManifestMatchesStagedBuild(stage, values) {
		t.Fatal("matching staged build refused")
	}
	build["sourceCommit"] = strings.Repeat("d", 40)
	write()
	if installManifestMatchesStagedBuild(stage, values) {
		t.Fatal("mismatched source admitted to offline startup")
	}
}

func TestInstallReleaseCustodyRefusesSymlinkAndChangedMode(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere.json")
	data, err := json.Marshal(installReleaseRecord{Schema: "farol.bootstrap-install/1", Phase: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "current.json")); err != nil {
		t.Fatal(err)
	}
	if err := checkedInstallRecord(dir); err == nil {
		t.Fatal("symlink custody admitted")
	}
	if err := os.Remove(filepath.Join(dir, "current.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "current.json"), data, 0644); err != nil {
		t.Fatal(err)
	}
	if err := checkedInstallRecord(dir); err == nil {
		t.Fatal("world-readable custody admitted")
	}
}

func TestInstallReleaseEmptySlotRequiresConfirmedProfileAndNoSidecars(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profile")
	app := filepath.Join(root, "Farol.app")
	candidate := installReleaseManifest{Version: "0.5.20", BuildVersion: "76"}
	state, err := inspectInstallProfile(context.Background(), profile, app, candidate)
	if err != nil || !state.fresh {
		t.Fatal(err)
	}
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectInstallProfile(context.Background(), profile, app, candidate); err == nil {
		t.Fatal("unconfirmed existing profile admitted")
	}
	if err := os.Remove(profile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app+".receipt.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectInstallProfile(context.Background(), profile, app, candidate); err == nil {
		t.Fatal("empty slot with existing receipt admitted")
	}
}

func TestInstallReleaseEmptySlotRefusesOccupiedPath(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "Farol.app")
	if err := installEmptySlotIdentity(app); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	if err := installEmptySlotIdentity(app); err == nil || err.Error() != "INSTALL_OCCUPIED_SLOT_UNSUPPORTED" {
		t.Fatalf("occupied slot admitted: %v", err)
	}
	if err := os.Remove(app); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, app); err != nil {
		t.Fatal(err)
	}
	if err := installEmptySlotIdentity(app); err == nil || err.Error() != "INSTALL_OCCUPIED_SLOT_UNSUPPORTED" {
		t.Fatalf("symlink slot admitted: %v", err)
	}
}

func TestInstallReleaseRefusesOnlyProductionProcessInventory(t *testing.T) {
	for _, name := range []string{
		"/Applications/Farol.app/Contents/MacOS/Farol",
		"/Applications/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron",
		"/Users/runner/Library/Application Support/io.github.legrch.farol/installed-updates/op/launch-Farol.app/Contents/MacOS/Farol",
		"/Users/runner/Downloads/Farol.app/Contents/Resources/app/farol-backend",
		"/Users/runner/Downloads/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron",
		"/Users/runner/build/farol-backend",
		"farol-backend",
	} {
		if err := classifyInstallProcesses("101 /usr/bin/login\n102 "+name+"\n", 42); err == nil {
			t.Fatalf("production process admitted: %q", name)
		}
	}
	for _, name := range []string{
		"/Applications/Farol Dev.app/Contents/MacOS/Farol Dev",
		"/Applications/Farol Dev.app/Contents/Resources/app/farol-backend",
		"/Applications/Farol Owner Preview.app/Contents/Resources/app/farol-backend",
		"/Applications/Another.app/Contents/Frameworks/Electron.app/Contents/MacOS/Electron",
	} {
		if err := classifyInstallProcesses("101 /usr/bin/login\n102 "+name+"\n", 42); err != nil {
			t.Fatalf("unrelated process refused: %q: %v", name, err)
		}
	}
	if err := classifyInstallProcesses("101 /usr/bin/login\n42 /private/tmp/verified-target/farol-backend\n", 42); err != nil {
		t.Fatalf("the adapter refused its own process: %v", err)
	}
	if err := classifyInstallProcesses("42 farol-backend\n43 farol-backend\n", 42); err == nil {
		t.Fatal("a second Farol backend was admitted")
	}
	if err := classifyInstallProcesses("unparsed process inventory\n", 42); err == nil {
		t.Fatal("malformed process inventory was admitted")
	}
}

func TestInstallReleaseResolvesShortElectronAtFinalFence(t *testing.T) {
	for _, tc := range []struct {
		name       string
		title      string
		resolved   string
		resolveErr bool
		wantError  string
	}{
		{"production primary", "Electron", "/Applications/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"production snapshot", "Electron", "/Users/runner/Library/Application Support/io.github.legrch.farol/installed-updates/op/launch-Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"production renderer helper", "Electron Helper (Renderer)", "/Applications/Farol.app/Contents/Frameworks/Electron Helper (Renderer).app/Contents/MacOS/Electron Helper (Renderer)", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"production GPU helper", "Farol Helper (GPU)", "/Applications/Farol.app/Contents/Frameworks/Farol Helper (GPU).app/Contents/MacOS/Farol Helper (GPU)", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"unrelated Electron", "Electron Helper", "/Applications/Another.app/Contents/MacOS/Electron Helper", false, ""},
		{"Dev short title", "Farol Dev", "/Applications/Farol Dev.app/Contents/MacOS/Farol Dev", false, ""},
		{"vanished PID", "Electron Helper (Renderer)", "", false, ""},
		{"live unreadable PID", "Electron Helper (Renderer)", "", true, "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := classifyInstallProcessesWithResolver("42 /private/tmp/staged.app/farol-backend\n43 "+tc.title+"\n", 42, func(pid int) (string, error) {
				calls++
				if pid != 43 {
					t.Fatalf("resolved unexpected PID %d", pid)
				}
				if tc.resolveErr {
					return "", os.ErrPermission
				}
				return tc.resolved, nil
			})
			if calls != 1 || (err == nil) != (tc.wantError == "") || err != nil && err.Error() != tc.wantError {
				t.Fatalf("calls=%d error=%v, want %q", calls, err, tc.wantError)
			}
		})
	}
}

func TestInstallReleaseResolverReadsCurrentExecutable(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS libproc only")
	}
	path, err := resolveInstallExecutable(context.Background(), os.Getpid())
	if err != nil || !filepath.IsAbs(path) {
		t.Fatalf("current executable unresolved: %q, %v", path, err)
	}
}

func TestInstallReleaseCustodyDistinguishesKnownRefusalFromUnknown(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&installmove.Failure{Code: "fence_refused"}, true},
		{&installmove.Failure{Code: "parent_replaced", Internal: true}, true},
		{context.DeadlineExceeded, true},
		{&installmove.Failure{Code: "move_uncertain", Uncertain: true}, false},
		{errors.New("unclassified outcome"), false},
	} {
		if got := installOutcomeKnownNoEffect(tc.err); got != tc.want {
			t.Fatalf("%v: known no-effect=%t, want %t", tc.err, got, tc.want)
		}
	}
}

// installReleaseUsage is the flag package's usage text for the command's flag set.
const installReleaseUsage = "Usage of run-install-release-swap:\n" +
	"  -evidence string\n    \tprivate attempt evidence\n" +
	"  -installed string\n    \tcanonical installation slot\n" +
	"  -manifest string\n    \tverified release manifest\n" +
	"  -staged-app string\n    \tprivate staged bundle\n"

// installReleaseFlags are well-formed flags for an evidence directory.
func installReleaseFlags(evidence string) []string {
	return []string{"--staged-app", filepath.Join(evidence, "staged.app"), "--manifest", filepath.Join(evidence, "farol-release.json"), "--installed", "/Applications/Farol.app", "--evidence", evidence}
}

func TestInstallReleaseRunInputRulesAreExact(t *testing.T) {
	evidence := "/private/tmp/farol-evidence"
	valid := installReleaseFlags(evidence)
	replace := func(flag, value string) []string {
		args := append([]string(nil), valid...)
		for i := 0; i < len(args); i += 2 {
			if args[i] == flag {
				args[i+1] = value
			}
		}
		return args
	}
	for _, tc := range []struct {
		name        string
		args        []string
		diagnostics string
	}{
		{"positional argument", append(append([]string(nil), valid...), "extra"), "INSTALL_INPUT_INVALID\n"},
		{"other slot", replace("--installed", "/Applications/Farol Dev.app"), "INSTALL_INPUT_INVALID\n"},
		{"relative slot", replace("--installed", "Farol.app"), "INSTALL_INPUT_INVALID\n"},
		{"empty evidence", []string{"--staged-app", "staged.app", "--manifest", "farol-release.json", "--installed", "/Applications/Farol.app", "--evidence", ""}, "INSTALL_INPUT_INVALID\n"},
		{"staged outside evidence", replace("--staged-app", "/private/tmp/other/staged.app"), "INSTALL_INPUT_INVALID\n"},
		{"staged other name", replace("--staged-app", filepath.Join(evidence, "Farol.app")), "INSTALL_INPUT_INVALID\n"},
		{"manifest outside evidence", replace("--manifest", "/private/tmp/other/farol-release.json"), "INSTALL_INPUT_INVALID\n"},
		{"manifest other name", replace("--manifest", filepath.Join(evidence, "manifest.json")), "INSTALL_INPUT_INVALID\n"},
		{"missing staged", valid[2:], "INSTALL_INPUT_INVALID\n"},
		{"help", []string{"-h"}, installReleaseUsage + "INSTALL_INPUT_INVALID\n"},
		{"flag without value", []string{"--evidence"}, "flag needs an argument: -evidence\n" + installReleaseUsage + "INSTALL_INPUT_INVALID\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output, diagnostics bytes.Buffer
			code := Run(append([]string{"run-install-release-swap"}, tc.args...), nil, nopWriteCloser{&output}, &diagnostics)
			if code != 2 || output.Len() != 0 || diagnostics.String() != tc.diagnostics {
				t.Fatalf("code=%d stdout=%q diagnostics=%q, want 2, nothing and %q", code, output.String(), diagnostics.String(), tc.diagnostics)
			}
		})
	}
}

// A swap refusal exits 1 with the error text and a newline on diagnostics and
// nothing on stdout. The evidence has no extracted backend, so this refusal
// comes before any custody, profile, slot or process observation.
func TestInstallReleaseRunReportsSwapRefusalOnDiagnostics(t *testing.T) {
	want := "INSTALL_TARGET_BACKEND_REQUIRED\n"
	if runtime.GOOS != "darwin" {
		want = "INSTALL_PLATFORM_UNSUPPORTED\n"
	}
	var output, diagnostics bytes.Buffer
	code := Run(append([]string{"run-install-release-swap"}, installReleaseFlags(t.TempDir())...), nil, nopWriteCloser{&output}, &diagnostics)
	if code != 1 || output.Len() != 0 || diagnostics.String() != want {
		t.Fatalf("code=%d stdout=%q diagnostics=%q, want 1, nothing and %q", code, output.String(), diagnostics.String(), want)
	}
}

// installReleaseManifestJSON is a complete stable release manifest that both
// the first read and the later full manifest check admit.
func installReleaseManifestJSON(t *testing.T, change func(map[string]any)) []byte {
	t.Helper()
	value := map[string]any{
		"schema": "farol.github-release/1", "repository": "legrch/farol",
		"channel": "stable", "product": "Farol", "bundleId": "io.github.legrch.farol",
		"version": "0.5.20", "buildVersion": "76", "sourceCommit": strings.Repeat("a", 40),
		"sourceTreeDigest": strings.Repeat("b", 64), "buildId": strings.Repeat("c", 64),
		"artifactSha256": strings.Repeat("d", 64), "archiveSha256": strings.Repeat("e", 64),
		"archiveName": "Farol-0.5.20-darwin-arm64.zip", "archiveSize": 1024,
		"platform": "darwin", "arch": "arm64", "signing": "unsigned",
		"notarized": false, "sourceDirty": false,
	}
	if change != nil {
		change(value)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The swap refuses in this order before it opens /Applications: platform,
// slot and account identity, the extracted target backend, the private
// evidence directory, the manifest, then the staged bundle directory. The
// executable is linked into the evidence only to reach the later refusals; no
// row reaches the custody, profile, slot, process or namespace steps.
func TestInstallReleaseSwapRefusesInOrderBeforeApplications(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type fixture struct {
		installed string
		backend   string // "", "copy", "symlink" or "link"
		mode      os.FileMode
		manifest  []byte
		staged    string // "", "directory" or "symlink"
	}
	valid := installReleaseManifestJSON(t, nil)
	for _, tc := range []struct {
		name string
		fixture
		want string
	}{
		{"other slot", fixture{installed: "/Applications/Farol Dev.app", backend: "link", mode: 0700, manifest: valid}, "INSTALL_IDENTITY_UNAVAILABLE"},
		{"no extracted backend", fixture{mode: 0700, manifest: valid}, "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"copied backend", fixture{backend: "copy", mode: 0700, manifest: valid}, "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"linked backend path", fixture{backend: "symlink", mode: 0700, manifest: valid}, "INSTALL_TARGET_BACKEND_REQUIRED"},
		{"shared evidence", fixture{backend: "link", mode: 0750, manifest: valid}, "INSTALL_PRIVATE_DIRECTORY_INVALID"},
		{"shared evidence before invalid manifest", fixture{backend: "link", mode: 0750}, "INSTALL_PRIVATE_DIRECTORY_INVALID"},
		{"missing manifest", fixture{backend: "link", mode: 0700}, "INSTALL_MANIFEST_INVALID"},
		{"invalid manifest before missing stage", fixture{backend: "link", mode: 0700, manifest: []byte("{}")}, "INSTALL_MANIFEST_INVALID"},
		{"missing stage", fixture{backend: "link", mode: 0700, manifest: valid}, "INSTALL_DIRECTORY_UNAVAILABLE"},
		{"linked stage", fixture{backend: "link", mode: 0700, manifest: valid, staged: "symlink"}, "INSTALL_DIRECTORY_UNAVAILABLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := t.TempDir()
			if tc.backend != "" {
				dir := filepath.Join(evidence, "extracted", "Farol.app", "Contents", "Resources", "app")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				backend := filepath.Join(dir, "farol-backend")
				switch tc.backend {
				case "copy":
					err = os.WriteFile(backend, []byte("not the running executable"), 0700)
				case "symlink":
					err = os.Symlink(self, backend)
				case "link":
					if err = os.Link(self, backend); err != nil {
						t.Skipf("the running executable cannot be linked into the evidence: %v", err)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.manifest != nil {
				if err := os.WriteFile(filepath.Join(evidence, "farol-release.json"), tc.manifest, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.staged == "symlink" {
				target := t.TempDir()
				if err := os.Symlink(target, filepath.Join(evidence, "staged.app")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(evidence, tc.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(evidence, 0700) })
			installed := tc.installed
			if installed == "" {
				installed = "/Applications/Farol.app"
			}
			input := installReleaseInput{staged: filepath.Join(evidence, "staged.app"), manifest: filepath.Join(evidence, "farol-release.json"), installed: installed, evidence: evidence}
			want := tc.want
			if runtime.GOOS != "darwin" {
				want = "INSTALL_PLATFORM_UNSUPPORTED"
			}
			var output bytes.Buffer
			err := installReleaseSwap(context.Background(), input, &output)
			if err == nil || err.Error() != want || output.Len() != 0 {
				t.Fatalf("error=%v stdout=%q, want %s and nothing", err, output.String(), want)
			}
		})
	}
}

func TestInstallReleasePrivateDirectoryRefusalIsExact(t *testing.T) {
	root := t.TempDir()
	private := filepath.Join(root, "private")
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	if err := privateInstallDirectory(private); err != nil {
		t.Fatalf("private directory refused: %v", err)
	}
	shared := filepath.Join(root, "shared")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{shared, link, file, filepath.Join(root, "missing")} {
		if err := privateInstallDirectory(path); err == nil || err.Error() != "INSTALL_PRIVATE_DIRECTORY_INVALID" {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

func TestInstallReleaseManifestReadIsExact(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "farol-release.json")
	valid := installReleaseManifestJSON(t, nil)
	if err := os.WriteFile(file, append(append([]byte(nil), valid...), '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := readInstallManifest(file)
	if err != nil {
		t.Fatal(err)
	}
	want := installReleaseManifest{Schema: "farol.github-release/1", Repository: "legrch/farol", Version: "0.5.20", BuildVersion: "76", Platform: "darwin", Arch: "arm64", ArtifactSha256: strings.Repeat("d", 64), BuildID: strings.Repeat("c", 64)}
	raw := m.Raw
	m.Raw = nil
	if m.Schema != want.Schema || m.Repository != want.Repository || m.Version != want.Version || m.BuildVersion != want.BuildVersion || m.Platform != want.Platform || m.Arch != want.Arch || m.ArtifactSha256 != want.ArtifactSha256 || m.BuildID != want.BuildID || !bytes.Equal(raw, append(append([]byte(nil), valid...), '\n')) {
		t.Fatalf("manifest = %+v raw=%q", m, raw)
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"schema", func(v map[string]any) { v["schema"] = "farol.github-release/2" }},
		{"repository", func(v map[string]any) { v["repository"] = "legrch/farol-releases" }},
		{"platform", func(v map[string]any) { v["platform"] = "linux" }},
		{"arch", func(v map[string]any) { v["arch"] = "x86_64" }},
		{"channel", func(v map[string]any) { v["channel"] = "owner-beta" }},
		{"short artifact", func(v map[string]any) { v["artifactSha256"] = strings.Repeat("d", 63) }},
		{"upper artifact", func(v map[string]any) { v["artifactSha256"] = strings.Repeat("D", 64) }},
		{"non-hex build", func(v map[string]any) { v["buildId"] = strings.Repeat("g", 64) }},
		{"two-part version", func(v map[string]any) { v["version"] = "0.5" }},
		{"prefixed version", func(v map[string]any) { v["version"] = "v0.5.20" }},
		{"padded version", func(v map[string]any) { v["version"] = "0.05.20" }},
		{"zero build version", func(v map[string]any) { v["buildVersion"] = "0" }},
		{"padded build version", func(v map[string]any) { v["buildVersion"] = "076" }},
		{"numeric build version", func(v map[string]any) { v["buildVersion"] = 76 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, installReleaseManifestJSON(t, tc.change), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := readInstallManifest(file); err == nil || err.Error() != "INSTALL_MANIFEST_INVALID" {
				t.Fatalf("manifest admitted or refused otherwise: %v", err)
			}
		})
	}
	large := append(append([]byte(nil), valid...), bytes.Repeat([]byte(" "), 65537-len(valid))...)
	if err := os.WriteFile(file, large, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readInstallManifest(file); err == nil || err.Error() != "INSTALL_MANIFEST_INVALID" {
		t.Fatalf("oversized manifest: %v", err)
	}
	if err := os.WriteFile(file, valid, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.json")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, root, filepath.Join(root, "missing.json")} {
		if _, err := readInstallManifest(path); err == nil || err.Error() != "INSTALL_MANIFEST_INVALID" {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

// The full manifest check runs after the profile and process observations,
// just before the intent record; readInstallManifest alone does not apply it.
func TestInstallReleaseFullManifestValues(t *testing.T) {
	values, valid := installManifestValues(installReleaseManifestJSON(t, nil), false)
	if !valid || values["version"] != "0.5.20" || values["buildVersion"] != "76" || values["buildId"] != strings.Repeat("c", 64) || values["artifactSha256"] != strings.Repeat("d", 64) || values["sourceCommit"] != strings.Repeat("a", 40) || values["sourceTreeDigest"] != strings.Repeat("b", 64) {
		t.Fatalf("complete manifest refused: %v %v", valid, values)
	}
	retained := installReleaseManifestJSON(t, func(v map[string]any) { v["repository"] = "legrch/farol-releases" })
	if _, valid := installManifestValues(retained, false); valid {
		t.Fatal("retained repository admitted for a new installation")
	}
	if _, valid := installManifestValues(retained, true); !valid {
		t.Fatal("retained repository refused where it is allowed")
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"missing product", func(v map[string]any) { delete(v, "product") }},
		{"unknown field", func(v map[string]any) { v["notes"] = "x" }},
		{"product", func(v map[string]any) { v["product"] = "Farol Dev" }},
		{"bundle", func(v map[string]any) { v["bundleId"] = "io.github.legrch.farol.dev" }},
		{"archive name", func(v map[string]any) { v["archiveName"] = "Farol-0.5.21-darwin-arm64.zip" }},
		{"archive size", func(v map[string]any) { v["archiveSize"] = 0 }},
		{"notarized", func(v map[string]any) { v["notarized"] = true }},
		{"dirty source", func(v map[string]any) { v["sourceDirty"] = true }},
		{"signing", func(v map[string]any) { v["signing"] = "developer-id" }},
		{"short source commit", func(v map[string]any) { v["sourceCommit"] = strings.Repeat("a", 39) }},
		{"string notarized", func(v map[string]any) { v["notarized"] = "false" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, valid := installManifestValues(installReleaseManifestJSON(t, tc.change), false); valid {
				t.Fatal("manifest admitted")
			}
		})
	}
}

func TestInstallReleaseStagedBuildMatchRefusals(t *testing.T) {
	values := map[string]string{
		"version": "0.5.20", "buildVersion": "76", "buildId": strings.Repeat("a", 64),
		"sourceCommit": strings.Repeat("b", 40), "sourceTreeDigest": strings.Repeat("c", 64),
	}
	base := func() map[string]any {
		return map[string]any{
			"version": values["version"], "buildVersion": values["buildVersion"],
			"buildId": values["buildId"], "sourceCommit": values["sourceCommit"],
			"sourceTreeDigest": values["sourceTreeDigest"], "updateChannel": "github-stable",
			"sourceDirty": false,
		}
	}
	stage := func(t *testing.T, build map[string]any) (string, string) {
		t.Helper()
		stage := t.TempDir()
		dir := filepath.Join(stage, "Contents", "Resources", "app")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "build-identity.json")
		if build != nil {
			data, err := json.Marshal(build)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return stage, file
	}
	if path, _ := stage(t, base()); !installManifestMatchesStagedBuild(path, values) {
		t.Fatal("matching staged build refused")
	}
	for _, key := range []string{"version", "buildVersion", "buildId", "sourceTreeDigest", "updateChannel", "sourceDirty"} {
		t.Run(key, func(t *testing.T) {
			build := base()
			build[key] = "changed"
			if key == "sourceDirty" {
				build[key] = true
			}
			if path, _ := stage(t, build); installManifestMatchesStagedBuild(path, values) {
				t.Fatal("changed staged build admitted")
			}
		})
	}
	t.Run("missing", func(t *testing.T) {
		if path, _ := stage(t, nil); installManifestMatchesStagedBuild(path, values) {
			t.Fatal("missing build identity admitted")
		}
	})
	t.Run("symlink", func(t *testing.T) {
		source, sourceFile := stage(t, base())
		path, file := stage(t, nil)
		if err := os.Symlink(sourceFile, file); err != nil {
			t.Fatal(err)
		}
		if !installManifestMatchesStagedBuild(source, values) || installManifestMatchesStagedBuild(path, values) {
			t.Fatal("linked build identity admitted")
		}
	})
	t.Run("oversized", func(t *testing.T) {
		path, file := stage(t, nil)
		data, err := json.Marshal(base())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(data, bytes.Repeat([]byte(" "), 65537-len(data))...), 0600); err != nil {
			t.Fatal(err)
		}
		if installManifestMatchesStagedBuild(path, values) {
			t.Fatal("oversized build identity admitted")
		}
	})
}

// A canceled context refuses both external observations before any process
// starts, so neither codesign nor ps runs here.
func TestInstallReleaseCanceledObservationsRefuseWithoutProcess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := installSignatures(ctx, t.TempDir()); err == nil || err.Error() != "INSTALL_SIGNATURE_INVALID" {
		t.Fatalf("signatures: %v", err)
	}
	if err := installProductionStopped(ctx); err == nil || err.Error() != "INSTALL_PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatalf("process observation: %v", err)
	}
}

func TestInstallReleaseProcessInventoryRefusalsAreExact(t *testing.T) {
	unresolved := func(int) (string, error) { return "", errors.New("unexpected resolve") }
	for _, tc := range []struct {
		name, output, want string
	}{
		{"empty", "", ""},
		{"blank lines and padding", "\n  101 /usr/bin/login  \n\n", ""},
		{"tab separator", "101\t/usr/bin/login\n", ""},
		{"production path", "101 /Applications/Farol.app/Contents/MacOS/Farol\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"case-folded path", "101 /Users/x/FAROL.APP/Contents/MacOS/x\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"installed execution", "101 /Users/x/Library/installed-execution/x\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"short primary title", "101 Farol\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"Dev backend", "101 /Applications/Farol Dev.app/Contents/Resources/app/farol-backend\n", ""},
		{"self even when production", "42 /Applications/Farol.app/Contents/MacOS/Farol\n", ""},
		{"production after malformed", "x /usr/bin/login\n101 Farol\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"malformed after production", "101 Farol\nx /usr/bin/login\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"pid only", "101\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"zero pid", "0 /usr/bin/login\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"negative pid", "-1 /usr/bin/login\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyInstallProcessesWithResolver(tc.output, 42, unresolved)
			if (err == nil) != (tc.want == "") || err != nil && err.Error() != tc.want {
				t.Fatalf("error=%v, want %q", err, tc.want)
			}
		})
	}
	if err := classifyInstallProcesses("101 farol-updater\n", 42); err == nil || err.Error() != "INSTALL_PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatalf("unresolvable short Farol title: %v", err)
	}
}

func TestInstallReleaseEmptySlotUnavailableIsExact(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := installEmptySlotIdentity(filepath.Join(file, "Farol.app")); err == nil || err.Error() != "INSTALL_SLOT_UNAVAILABLE" {
		t.Fatalf("unobservable slot: %v", err)
	}
}

func TestInstallReleaseCustodyRefusalIsExact(t *testing.T) {
	manifest := installReleaseManifestJSON(t, nil)
	completed := installReleaseRecord{Schema: "farol.bootstrap-install/2", ID: strings.Repeat("f", 32), Phase: "completed", Version: "0.5.20", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64), Installed: "/Applications/Farol.app", Profile: "/Users/owner/Library/Application Support/io.github.legrch.farol", Manifest: manifest}
	write := func(t *testing.T, dir string, value any, mode os.FileMode) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "current.json"), data, mode); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	if err := checkedInstallRecord(dir); err != nil {
		t.Fatalf("absent custody record refused: %v", err)
	}
	write(t, dir, completed, 0600)
	if err := checkedInstallRecord(dir); err != nil {
		t.Fatalf("completed custody record refused: %v", err)
	}
	refused := completed
	refused.Phase = "refused"
	write(t, dir, refused, 0600)
	if err := checkedInstallRecord(dir); err != nil {
		t.Fatalf("refused custody record refused: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*installReleaseRecord)
	}{
		{"pending", func(r *installReleaseRecord) { r.Phase = "pending" }},
		{"unknown schema", func(r *installReleaseRecord) { r.Schema = "farol.bootstrap-install/3" }},
		{"short id", func(r *installReleaseRecord) { r.ID = strings.Repeat("f", 31) }},
		{"upper id", func(r *installReleaseRecord) { r.ID = strings.Repeat("F", 32) }},
		{"other slot", func(r *installReleaseRecord) { r.Installed = "/Applications/Farol Dev.app" }},
		{"no profile", func(r *installReleaseRecord) { r.Profile = "" }},
		{"version", func(r *installReleaseRecord) { r.Version = "0.5.21" }},
		{"build", func(r *installReleaseRecord) { r.BuildID = strings.Repeat("0", 64) }},
		{"manifest", func(r *installReleaseRecord) { r.Manifest = json.RawMessage(`{}`) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			record := completed
			tc.change(&record)
			write(t, dir, record, 0600)
			if err := checkedInstallRecord(dir); err == nil || err.Error() != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
				t.Fatalf("custody admitted or refused otherwise: %v", err)
			}
		})
	}
	t.Run("unknown field", func(t *testing.T) {
		dir := t.TempDir()
		var object map[string]any
		data, _ := json.Marshal(completed)
		if err := json.Unmarshal(data, &object); err != nil {
			t.Fatal(err)
		}
		object["extra"] = true
		write(t, dir, object, 0600)
		if err := checkedInstallRecord(dir); err == nil || err.Error() != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
			t.Fatalf("custody with an unknown field: %v", err)
		}
	})
	t.Run("oversized", func(t *testing.T) {
		dir := t.TempDir()
		record := installReleaseRecord{Schema: "farol.bootstrap-install/1", Phase: "completed", Version: strings.Repeat("9", 4097)}
		write(t, dir, record, 0600)
		if err := checkedInstallRecord(dir); err == nil || err.Error() != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
			t.Fatalf("oversized custody: %v", err)
		}
	})
	t.Run("directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "current.json"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := checkedInstallRecord(dir); err == nil || err.Error() != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
			t.Fatalf("directory custody: %v", err)
		}
	})
	t.Run("mode", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, completed, 0644)
		if err := checkedInstallRecord(dir); err == nil || err.Error() != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
			t.Fatalf("shared custody: %v", err)
		}
	})
}

// The record bytes are the compact JSON of the fields in declaration order;
// the manifest is the verified file compacted, and every phase replaces the
// same current.json through one temporary name.
func TestInstallReleaseRecordBytesAndPhases(t *testing.T) {
	dir := t.TempDir()
	manifest := append(bytes.ReplaceAll(installReleaseManifestJSON(t, nil), []byte(","), []byte(", ")), '\n')
	record := installReleaseRecord{Schema: "farol.bootstrap-install/2", ID: strings.Repeat("0123456789abcdef", 2), Phase: "pending", Version: "0.5.20", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64), Installed: "/Applications/Farol.app", Profile: "/Users/owner/Library/Application Support/io.github.legrch.farol", Manifest: manifest}
	compact := bytes.ReplaceAll(bytes.TrimSuffix(manifest, []byte("\n")), []byte(", "), []byte(","))
	for _, phase := range []string{"pending", "refused", "completed"} {
		record.Phase = phase
		if err := writeInstallRecord(dir, record); err != nil {
			t.Fatal(err)
		}
		want := `{"schema":"farol.bootstrap-install/2","id":"0123456789abcdef0123456789abcdef","phase":"` + phase + `","version":"0.5.20","buildId":"` + strings.Repeat("c", 64) + `","digest":"` + strings.Repeat("d", 64) + `","installed":"/Applications/Farol.app","profile":"/Users/owner/Library/Application Support/io.github.legrch.farol","manifest":` + string(compact) + `}`
		data, err := os.ReadFile(filepath.Join(dir, "current.json"))
		if err != nil || string(data) != want {
			t.Fatalf("%s record = %s, %v\nwant %s", phase, data, err, want)
		}
		info, err := os.Lstat(filepath.Join(dir, "current.json"))
		if err != nil || info.Mode() != 0600 {
			t.Fatalf("%s record mode = %v, %v", phase, info, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 {
			t.Fatalf("%s left %d entries, %v", phase, len(entries), err)
		}
		if err := checkedInstallRecord(dir); (err == nil) != (phase != "pending") {
			t.Fatalf("%s admission = %v", phase, err)
		}
	}
	minimal := installReleaseRecord{Schema: "farol.bootstrap-install/1", ID: strings.Repeat("a", 32), Phase: "completed"}
	if err := writeInstallRecord(dir, minimal); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "current.json")); err != nil || string(data) != `{"schema":"farol.bootstrap-install/1","id":"`+strings.Repeat("a", 32)+`","phase":"completed","version":"","buildId":"","digest":""}` {
		t.Fatalf("minimal record = %s, %v", data, err)
	}
}

func TestInstallReleaseRecordWriteFailuresAreExact(t *testing.T) {
	record := installReleaseRecord{Schema: "farol.bootstrap-install/2", ID: strings.Repeat("a", 32), Phase: "pending"}
	t.Run("missing directory", func(t *testing.T) {
		if err := writeInstallRecord(filepath.Join(t.TempDir(), "missing"), record); err == nil || err.Error() != "INSTALL_CUSTODY_UNAVAILABLE" {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("leftover temporary", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "."+record.ID+".tmp"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := writeInstallRecord(dir, record); err == nil || err.Error() != "INSTALL_CUSTODY_UNAVAILABLE" {
			t.Fatalf("error = %v", err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "current.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("current.json written: %v", err)
		}
	})
	t.Run("oversized", func(t *testing.T) {
		dir := t.TempDir()
		large := record
		large.Version = strings.Repeat("9", 4096)
		if err := writeInstallRecord(dir, large); err == nil || err.Error() != "INSTALL_CUSTODY_UNAVAILABLE" {
			t.Fatalf("error = %v", err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("oversized record left %d entries, %v", len(entries), err)
		}
	})
	t.Run("rename refused", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "current.json"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeInstallRecord(dir, record); err == nil || err.Error() != "INSTALL_CUSTODY_OUTCOME_UNKNOWN" {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestInstallReleaseDirectoryIdentity(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := openInstallDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	identity, err := installIdentity(f)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	if identity.Device != strconv.FormatUint(uint64(st.Dev), 10) || identity.Inode != strconv.FormatUint(uint64(st.Ino), 10) {
		t.Fatalf("identity = %+v, want %d/%d", identity, st.Dev, st.Ino)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, file, filepath.Join(root, "missing")} {
		if f, err := openInstallDirectory(path); err == nil || err.Error() != "INSTALL_DIRECTORY_UNAVAILABLE" {
			if f != nil {
				f.Close()
			}
			t.Fatalf("%s: %v", path, err)
		}
	}
}

// Verification after the move reports every failure as one unknown result.
// These rows fail before the signature step, so no codesign runs.
func TestInstallReleaseInstalledVerificationIsUnknown(t *testing.T) {
	root := t.TempDir()
	parent, err := openInstallDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	m := installReleaseManifest{Version: "0.5.20", BuildVersion: "76", ArtifactSha256: strings.Repeat("d", 64), BuildID: strings.Repeat("c", 64)}
	if err := verifyInstalledRelease(context.Background(), parent, filepath.Join(root, "Farol.app"), m); err == nil || err.Error() != "INSTALL_RESULT_UNKNOWN" {
		t.Fatalf("missing installation: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "Farol.app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := verifyInstalledRelease(context.Background(), parent, filepath.Join(root, "Farol.app"), m); err == nil || err.Error() != "INSTALL_RESULT_UNKNOWN" {
		t.Fatalf("empty installation: %v", err)
	}
}

// These rows repeat the pending cancellation-precedence table (legrch/farol#412)
// so the move keeps them whichever lands first: an uncertain Failure outranks a
// cancellation next to it, a bare cancellation is known no effect, and a
// certain Failure next to a cancellation stays a known refusal.
func TestInstallReleaseOutcomeFailureOutranksCancellation(t *testing.T) {
	uncertain := func() error { return &installmove.Failure{Code: "move_uncertain", Uncertain: true} }
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{context.Canceled, true},
		{fmt.Errorf("before dispatch: %w", context.DeadlineExceeded), true},
		{errors.Join(uncertain(), context.Canceled), false},
		{errors.Join(uncertain(), context.DeadlineExceeded), false},
		{fmt.Errorf("swap: %w", errors.Join(context.Canceled, uncertain())), false},
		{errors.Join(&installmove.Failure{Code: "fence_refused"}, context.Canceled), true},
		{&installmove.Failure{Code: "exchange_uncertain", Uncertain: true, Internal: true}, false},
		{&installmove.Failure{Code: "destination_exists"}, true},
	} {
		if got := installOutcomeKnownNoEffect(tc.err); got != tc.want {
			t.Fatalf("%v: known no-effect=%t, want %t", tc.err, got, tc.want)
		}
	}
}
