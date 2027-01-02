package settings

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/tests/support/kinds"
)

// finished is a document that can be saved, of a setup that the build of verified
// has completed.
func finished(t *testing.T) *document.Object {
	t.Helper()
	const at = `"2026-10-04T09:00:00.000Z"`
	build, digest := `"`+strings.Repeat("c", 64)+`"`, `"`+strings.Repeat("d", 64)+`"`
	saved := verified(t).With("setup.chatgpt.reachable", "reachable")
	for member, text := range map[string]string{
		"connectors.secureMcp.tunnelId":   `"t"`,
		"connectors.secureMcp.credential": `"stored"`,
		"connectors.secureMcp.tunnelClient": `{"executablePath":"/x","executableSha256":` + digest +
			`,"version":"1.0.0","protocol":"openai-tunnel-client/v1","verifiedAt":` + at + `}`,
		"connectors.secureMcp.chatgptApp": `{"name":"Farol","tunnelId":"t","connectorGeneration":1}`,
		"connectors.secureMcp.runtime": `{"state":"ready","connectorGeneration":1,"runtimeGeneration":` + digest +
			`,"computerGeneration":1,"buildId":` + build + `,"observedAt":` + at + `}`,
		"connectors.secureMcp.attachment": `{"tunnelId":"t","workspaceId":"` + folderID + `","connectorGeneration":1,"runtimeGeneration":` + digest +
			`,"computerGeneration":1,"buildId":` + build + `,"challengeSha256":` + digest + `,"receiptSha256":` + digest + `,"verifiedAt":` + at + `}`,
		"setup.chatgpt.verified": `{"profile":"p","configRevision":1,"workspaceId":null,"runtimeGeneration":"r","buildId":` + build + `,"protocol":"p","verifiedAt":` + at + `}`,
		"setup.connect.verified": `{"profile":"p","configRevision":1,"workspaceId":"` + folderID + `","runtimeGeneration":` + digest +
			`,"buildId":` + build + `,"protocol":"p","verifiedAt":` + at + `}`,
	} {
		value, err := document.Decode([]byte(text))
		if err != nil {
			t.Fatal(member, err)
		}
		saved = saved.With(member, value)
	}
	saved, err := document.Parse(saved)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// The build that judges a recorded Finish is the running one, which the owner is
// told and no request names.
func TestARecordedFinishIsJudgedUnderTheRunningBuild(t *testing.T) {
	build := strings.Repeat("c", 64)
	finish := request.Asked{
		Kind:  "journey",
		Input: []byte(signedInFinish("authenticated", build)),
	}
	for running, judged := range map[string]bool{
		build:                   true,
		strings.Repeat("b", 64): false,
		"":                      false,
	} {
		s, _ := open(t, finished(t))
		s.deps.BuildID = running
		result := s.Ask(t.Context(), finish)
		status, code := Refused, "SETUP_INCOMPLETE"
		if judged {
			status, code = Done, ""
		}
		if result.Status != status || result.Code != code || result.Document.Flag("setup.journey.dismissed") != judged {
			t.Errorf("under %.1s: %+v", running, result)
		}
	}
}

// The desktop records what it measured and what the owner prefers. Every other
// change is refused here however well its input reads, one nobody listed too:
// the authority's owner makes what a command of the authority applies, and the
// owners of the key, the connector and the edits make theirs.
func TestOnlyWhatTheDesktopRecordsIsReadFromIt(t *testing.T) {
	digest := strings.Repeat("a", 64)
	const folder, identity = `"workspaceId":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"`, `"rootIdentity":{"device":"1","inode":"2"}`
	recorded := map[string]string{
		"claude":         `{"enabled":false,"folders":[],"commands":"none"}`,
		"general":        `{"openAtLaunch":"activity","sidebarDefault":"rail","activityDetail":"technical"}`,
		"visitStep":      `{"step":"chatgpt"}`,
		"journey":        `{"currentStep":"verify","dismissed":false,"signIn":null}`,
		"observeChatGpt": `{"observation":{"state":"signed_out"},"preserve":false}`,
		"selectClient":   `{"executablePath":"/x","executableSha256":"` + digest + `","version":"1.0.0","protocol":"openai-tunnel-client/v1"}`,
		"selectApp":      `{"name":"Farol","tunnelId":"tunnel_fixture","connectorGeneration":1}`,
	}
	applied := map[string]string{
		"rename":          `{"name":"A"}`,
		"remove":          `{` + folder + `}`,
		"exclude":         `{` + folder + `,"excludedPaths":[]}`,
		"access":          `{` + folder + `,"access":"write"}`,
		"history":         `{` + folder + `,"approved":true}`,
		"commands":        `{"commands":"workspace"}`,
		"policy":          `{"filePolicy":"approved-roots-v1"}`,
		"clearCodexHost":  `{}`,
		"clearCodexRoute": `{}`,
		"keep":            `{}`,
	}
	others := map[string]string{
		"add":                `{"id":"i","home":"/h","root":"/r","label":"l","access":"write",` + identity + `}`,
		"verify":             `{` + folder + `,"profile":"p","runtimeGeneration":"g","buildId":"` + digest + `","protocol":"p","checkedAt":"","verifiedAt":"",` + identity + `}`,
		"bind":               `{` + folder + `,"expectedRevision":1,"expectedRoot":"/r",` + identity + `}`,
		"check":              `{` + folder + `,"expectedGeneration":1,"buildId":"` + digest + `",` + identity + `,"success":true,"at":""}`,
		"drift":              `{"drifted":[]}`,
		"uncertain":          `{` + folder + `}`,
		"observeRuntime":     `{"state":"ready","runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest + `"}`,
		"publishStop":        `{"purpose":"stop"}`,
		"selectTunnel":       `{"tunnelId":"tunnel_fixture"}`,
		"recordCredential":   `{"credential":"stored"}`,
		"beginCredential":    `{}`,
		"completeCredential": `{"tunnelId":"tunnel_fixture","generation":1,"revision":2}`,
		"releaseCredential":  `{"generation":1,"revision":2}`,
	}
	for _, kind := range kinds.Settings {
		input, records := recorded[kind]
		theirs, applies := applied[kind]
		if !records && applies {
			input = theirs
		} else if other, listed := others[kind]; listed {
			input = other
		} else if !records {
			t.Error("a change no test names", kind)
		}
		if applies != admission.Applied(kind) {
			t.Error("applied by a command of the authority:", kind, !applies)
		}
		if _, err := (request.Asked{
			Kind:  kind,
			Input: []byte(input),
		}).Command(""); err != nil {
			t.Fatal(kind, "is not the input the change reads:", err)
		}
		s, w := open(t, first(t))
		ask := request.Asked{
			Kind:  kind,
			Now:   "2026-12-23T00:00:00.000Z",
			Input: []byte(input),
		}
		if kind == "claude" {
			ask.Revision = new(w.file.Count("revision"))
		} else {
			checkOtherChoice(t, ask)
		}
		result := s.Ask(t.Context(), ask)
		if refused := result.Status == Refused && result.Code == "SETTINGS_INPUT_INVALID"; refused == records || refused && w.order() != "" {
			t.Errorf("%s is recorded: %v, %+v", kind, !refused, result)
		}
	}
	// Whatever is added to the kinds is refused until it is named here too.
	for _, kind := range kinds.Settings {
		if _, listed := recorded[kind]; !listed && (request.Change{Kind: kind}).Recordable() {
			t.Error("the desktop records a kind no test names:", kind)
		}
	}
}

func TestAnInvalidCommandPrecedesAValidRecord(t *testing.T) {
	s, w := open(t, first(t))
	general := request.Asked{
		Kind:  "general",
		Now:   "2026-12-25T00:00:00.000Z",
		Input: []byte(`{"openAtLaunch":"activity","sidebarDefault":"rail","activityDetail":"technical"}`),
	}
	record := func() Outcome {
		t.Helper()
		result := s.Ask(t.Context(), general)
		return result
	}
	result := s.Ask(t.Context(), request.Asked{
		Kind:  "general",
		Input: []byte(`{}`),
	})
	outcome(t, result, Refused, "SETTINGS_INPUT_INVALID")
	outcome(t, record(), Done, "")
	if w.file.Text("general.openAtLaunch") != "activity" {
		t.Fatal(w.file.Text("general.openAtLaunch"))
	}
}

// signedInFinish is a Finish beside the sign-in the desktop saw and the build it
// was checked under.
func signedInFinish(state, build string) string {
	const reading = `{"documentGeneration":1,"sequence":1}`
	return `{"currentStep":"connect","dismissed":true,"signIn":{"state":"` + state + `","binding":` + reading +
		`,"check":{"buildId":"` + build + `","binding":` + reading + `}}}`
}

// A missing grant and an explicit off choice must yield identical bytes for
// every other kind once the explicit choice is removed.
func checkOtherChoice(t *testing.T, ask request.Asked) {
	t.Helper()
	change, err := ask.Decided()
	if err != nil {
		t.Fatal(ask.Kind, err)
	}
	before := verified(t)
	grant, err := document.Decode([]byte(`{"generation":2,"enabled":false,"folders":[],"commands":"workspace"}`))
	if err != nil {
		t.Fatal(err)
	}
	plain, plainErr := change(before)
	explicit, explicitErr := change(before.With("connectors.claude", grant))
	if plainErr != nil || explicitErr != nil {
		if !reflect.DeepEqual(plainErr, explicitErr) {
			t.Error(ask.Kind, plainErr, explicitErr)
		}
		return
	}
	if plain.At("connectors.claude") != nil || !document.Same(explicit.At("connectors.claude"), grant) ||
		!bytes.Equal(document.File(plain), document.File(explicit.Without("connectors.claude"))) {
		t.Error(ask.Kind, "changed the bytes for an absent grant")
	}
}
