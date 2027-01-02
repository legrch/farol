//go:build unix

package startup_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// legacyRoute prepares a profile and the saved route that belongs to it.
func legacyRoute(t *testing.T, launch nativeLaunch) (route map[string]any) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	object := func(text string) any {
		t.Helper()
		value, err := document.Decode([]byte(text))
		must(err)
		return value
	}
	folder := filepath.Join(launch.Profile.Root, "project")
	must(os.MkdirAll(filepath.Join(folder, ".git"), 0o700))
	info, err := os.Lstat(folder)
	must(err)
	stat := info.Sys().(*syscall.Stat_t)
	device, inode := strconv.FormatUint(uint64(stat.Dev), 10), strconv.FormatUint(stat.Ino, 10)
	const workspace = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	digest := strings.Repeat("a", 64)
	held, err := document.Default(launch.ComputerID)
	must(err)
	held, err = settings.RecordHost(settings.Host{
		ExecutablePath:   "/synthetic/codex",
		ExecutableSHA256: digest,
		Version:          "1.2.3",
		Protocol:         "codex-app-server/v2",
		SchemaSHA256:     digest,
		BuildID:          digest,
	}, "2026-12-27T09:00:00.000Z")(held)
	must(err)
	generation := held.Count("computer.generation")
	held = held.With("tasks", object(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"main","models":{"main":{"model":"fixture-model"}}}}}`)).
		With("computer.workspaces", []any{object(`{"workspaceId":"` + workspace + `","root":"` + folder + `","label":"Project","access":"write","excludedPaths":[],` +
			`"rootIdentity":{"device":"` + device + `","inode":"` + inode + `"},"gitHistoryApproved":true,` +
			`"gitMetadata":{"gitDirectory":"` + folder + `/.git","commonDirectory":"` + folder + `/.git"}}`)}).
		With("setup.computer.verified", object(`{"profile":"p","configRevision":`+strconv.FormatUint(generation, 10)+`,"workspaceId":"`+workspace+`",`+
			`"runtimeGeneration":"r","buildId":"`+digest+`","protocol":"p","verifiedAt":"2026-12-27T09:00:00.000Z"}`))
	must(os.WriteFile(filepath.Join(launch.StateDirectory, "config.json"), document.File(held), 0o600))
	rooted := map[string]any{
		"device": device,
		"inode":  inode,
	}
	return map[string]any{
		"transport":          "codex-shared-proxy/v1",
		"socketPath":         "/synthetic/socket",
		"expectedCodexHome":  "/synthetic/home",
		"workspaceId":        workspace,
		"projectId":          workspace,
		"projectRoot":        folder,
		"projectIdentity":    rooted,
		"writerIdentity":     rooted,
		"gitCommonDirectory": folder + "/.git",
		"execution": map[string]any{
			"sandbox":        "read-only",
			"approvalPolicy": "on-request",
		},
		"harness":            "codex",
		"computerGeneration": generation,
		"hostGeneration":     held.Count("nativeHosts.generation"),
		"approvedAt":         "2026-12-27T10:00:00.000Z",
		"expiresAt":          int64(1798372800000),
	}
}

// The wire refuses an attempt to write a route through either settings entry.
func TestNoWireCommandSavesARoute(t *testing.T) {
	launch := stateful(t, launchFixture(t, false))
	launch.OwnerID = "owner-desktop"
	route := legacyRoute(t, launch)
	s := beginOn(t, launch)
	s.push("1", false)
	saved := func() []byte {
		raw, err := os.ReadFile(filepath.Join(launch.StateDirectory, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := saved()
	told, err := json.Marshal(route)
	if err != nil {
		t.Fatal(err)
	}
	command := maps.Clone(route)
	command["kind"] = "host.configure-codex-tasks"
	named, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	change := wire.SettingsDocumentChange{
		Kind:  "codexRoute",
		Now:   "2026-12-27T10:00:00.000Z",
		Input: string(told),
	}
	made := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change",
		wire.ComputerAuthorityChange{
			Command: string(named),
			Change:  &change,
		})
	if made.Status != "refused" || code(made.Code) != "SETTINGS_INPUT_INVALID" {
		t.Error("as a command of the owner: ", made.Status, code(made.Code))
	}
	answer := ask[wire.SettingsDocumentAnswer](s, "computer.settings.document.change", change)
	if answer.Status != "refused" || code(answer.Code) != "SETTINGS_INPUT_INVALID" {
		t.Error("as a change of the settings: ", answer.Status, code(answer.Code))
	}
	if after := saved(); !bytes.Equal(after, before) {
		t.Errorf("the settings were changed: %s", after)
	}
}

// A saved profile can still supply a route until its owner clears it in Settings.
func TestTheDesktopClearsASavedRoute(t *testing.T) {
	launch := stateful(t, launchFixture(t, false))
	launch.OwnerID = "owner-desktop"
	route := legacyRoute(t, launch)
	path := filepath.Join(launch.StateDirectory, "config.json")
	read := func() *document.Object {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := document.Read(raw)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	route["observeThreadId"] = "0e4b2463-5506-47d5-a1a0-b4b84e941301"
	route["observeTurnId"] = "turn-exact_1"
	raw, err := json.Marshal(route)
	if err != nil {
		t.Fatal(err)
	}
	value, err := document.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := document.Parse(read().With("nativeHosts.taskRoute", value))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, document.File(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	s := beginOn(t, launch)
	s.push("1", false)
	if !document.Same(read().At("nativeHosts.taskRoute"), saved.At("nativeHosts.taskRoute")) {
		t.Fatal("startup changed the saved route")
	}
	for range 2 {
		revision := read().Count("revision")
		answer := ask[wire.ComputerAuthorityChanged](s, "computer.authority.change", wire.ComputerAuthorityChange{
			Command: `{"kind":"host.clear-codex-tasks"}`,
			Change: &wire.SettingsDocumentChange{
				Kind:  "clearCodexRoute",
				Now:   "2026-12-27T10:00:00.000Z",
				Input: "{}",
			},
		})
		if answer.Status != "done" || read().At("nativeHosts.taskRoute") != nil || read().Count("revision") != revision+1 {
			t.Fatal("clear failed", answer.Status, code(answer.Code))
		}
	}
}

func TestSavedRoutesRejectInvalidObservationIDs(t *testing.T) {
	launch := stateful(t, launchFixture(t, false))
	input := legacyRoute(t, launch)
	value, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := document.Decode(value)
	if err != nil {
		t.Fatal(err)
	}
	route := decoded.(*document.Object)
	raw, err := os.ReadFile(filepath.Join(launch.StateDirectory, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := document.Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	const thread = "0e4b2463-5506-47d5-a1a0-b4b84e941301"
	for name, invalid := range map[string]*document.Object{
		"turn without a thread": route.With("observeTurnId", "turn-exact"),
		"another thread shape":  route.With("observeThreadId", "not-a-thread"),
		"empty turn":            route.With("observeThreadId", thread).With("observeTurnId", ""),
		"foreign turn":          route.With("observeThreadId", thread).With("observeTurnId", "elsewhere/path"),
		"null turn":             route.With("observeThreadId", thread).With("observeTurnId", nil),
	} {
		if _, err := document.Read(document.File(held.With("nativeHosts.taskRoute", invalid))); err == nil {
			t.Error(name)
		}
	}
}
