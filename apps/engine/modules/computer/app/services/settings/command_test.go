package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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

// The build that judges a recorded Finish is the running one, which the service is
// told and no request names.
func TestARecordedFinishIsJudgedUnderTheRunningBuild(t *testing.T) {
	build := strings.Repeat("c", 64)
	finish := RecordCommand{Asked: Asked{Kind: "journey", Input: []byte(signedInFinish("authenticated", build))}}
	for running, judged := range map[string]bool{build: true, strings.Repeat("b", 64): false, "": false} {
		s, _ := open(t, finished(t))
		s.deps.BuildID = running
		result, err := s.Record(t.Context(), finish)
		if err != nil {
			t.Fatal(err)
		}
		status, code := Refused, "SETUP_INCOMPLETE"
		if judged {
			status, code = Done, ""
		}
		if result.Status != status || result.Code != code || result.Document.Flag("setup.journey.dismissed") != judged {
			t.Errorf("under %.1s: %+v", running, result.Outcome)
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
		"capture": `{}`, "general": "", "visitStep": `{"step":"chatgpt"}`, "journey": `{"currentStep":"verify","dismissed":false,"signIn":null}`,
		"observeChatGpt": `{"observation":{"state":"signed_out"},"preserve":false}`,
		"selectClient":   `{"executablePath":"/x","executableSha256":"` + digest + `","version":"1.0.0","protocol":"openai-tunnel-client/v1"}`,
		"selectApp":      `{"name":"Farol","tunnelId":"tunnel_fixture","connectorGeneration":1}`,
	}
	applied := map[string]string{
		"rename": `{"name":"A"}`, "remove": `{` + folder + `}`, "exclude": `{` + folder + `,"excludedPaths":[]}`,
		"access": `{` + folder + `,"access":"write"}`, "history": `{` + folder + `,"approved":true}`, "commands": `{"commands":"workspace"}`,
		"policy": `{"filePolicy":"approved-roots-v1"}`, "clearCodexHost": `{}`, "clearCodexRoute": `{}`, "keep": `{}`,
	}
	others := map[string]string{
		"add":    `{"id":"i","home":"/h","root":"/r","label":"l","access":"write",` + identity + `}`,
		"verify": `{` + folder + `,"profile":"p","runtimeGeneration":"g","buildId":"` + digest + `","protocol":"p","checkedAt":"","verifiedAt":"",` + identity + `}`,
		"bind":   `{` + folder + `,"expectedRevision":1,"expectedRoot":"/r",` + identity + `}`,
		"check":  `{` + folder + `,"expectedGeneration":1,"buildId":"` + digest + `",` + identity + `,"success":true,"at":""}`,
		"drift":  `{"drifted":[]}`, "uncertain": `{` + folder + `}`,
		"observeRuntime": `{"state":"ready","runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest + `"}`,
		"prepareChallenge": `{"challenge":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","runtimeGeneration":"` + digest +
			`","computerGeneration":1,"buildId":"` + digest + `"}`,
		"publishStop":  `{"purpose":"stop"}`,
		"selectTunnel": `{"tunnelId":"tunnel_fixture"}`, "recordCredential": `{"credential":"stored"}`, "beginCredential": `{}`,
		"completeCredential": `{"tunnelId":"tunnel_fixture","generation":1,"revision":2}`, "releaseCredential": `{"generation":1,"revision":2}`,
		"recordPending": `{"runtimeGeneration":"` + digest + `"}`, "clearPending": `{}`,
		"attach": `{"workspaceId":null,"runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest +
			`","challengeSha256":"` + digest + `","receiptSha256":"` + digest + `"}`,
	}
	kinds := map[string]bool{}
	for kind := range ruled {
		kinds[kind] = true
	}
	for kind := range edits {
		kinds[kind] = true
	}
	for kind := range kinds {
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
		if input == "" {
			continue
		}
		if _, err := (Asked{Kind: kind, Input: []byte(input)}).Command(""); err != nil {
			t.Fatal(kind, "is not the input the change reads:", err)
		}
		s, w := open(t, first(t))
		result, err := s.Record(t.Context(), RecordCommand{Asked: Asked{Kind: kind, Now: "2026-12-23T00:00:00.000Z", Input: []byte(input)}})
		if err != nil {
			t.Fatal(kind, err)
		}
		if refused := result.Status == Refused && result.Code == "SETTINGS_INPUT_INVALID"; refused == records || refused && w.order() != "" {
			t.Errorf("%s is recorded: %v, %+v", kind, !refused, result.Outcome)
		}
	}
	// Whatever is added to the kinds is refused until it is named here too.
	for kind := range recordable {
		if _, listed := recorded[kind]; !listed {
			t.Error("the desktop records a kind no test names:", kind)
		}
	}
}

// While an update holds the authority no record is made, and the refused one is
// asked for again.
func TestAnUpdateKeepsARecordOut(t *testing.T) {
	s, w := open(t, first(t))
	under, held := 0, true
	s.deps.Work = func() (func(), bool) {
		if held {
			return nil, false
		}
		under++
		return func() {
			if w.file.Text("general.openAtLaunch") != "activity" {
				t.Error("left before the record was made")
			}
			under--
		}, true
	}
	general := RecordCommand{Asked: Asked{Kind: "general", Now: "2026-12-25T00:00:00.000Z",
		Input: []byte(`{"openAtLaunch":"activity","sidebarDefault":"rail","activityDetail":"technical"}`)}}
	record := func() Outcome {
		t.Helper()
		result, err := s.Record(t.Context(), general)
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	outcome(t, record(), Refused, "AUTHORITY_CHANGE_IN_PROGRESS")
	if got := w.order(); got != "" {
		t.Fatal(got)
	}
	// An input that is no change is refused as one, whoever holds what.
	result, err := s.Record(t.Context(), RecordCommand{Asked: Asked{Kind: "general", Input: []byte(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, result.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	held = false
	outcome(t, record(), Done, "")
	if under != 0 || w.file.Text("general.openAtLaunch") != "activity" {
		t.Fatal(under, w.file.Text("general.openAtLaunch"))
	}
}
