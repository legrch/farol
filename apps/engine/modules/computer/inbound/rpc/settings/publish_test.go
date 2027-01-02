package settings

import (
	"strconv"
	"testing"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestAPublicationIsAskedWithWhatTheCallCarries(t *testing.T) {
	owner := &recorder{outcome: settingscap.Outcome{
		Status:     settingscap.Done,
		Document:   small(),
		Assessment: described,
		Steps: settings.Steps{
			Signin:     true,
			Connection: true,
		},
		Sequence: 5,
		Served:   granted(),
	}}
	methods := served(t, owner)
	answers(t, call(t, methods, publishing, "bare", `{}`),
		`{"status":"done","state":{"sequence":"5","document":"`+encoded+`","served":"granted",`+publication+`,`+assessmentJSON+`,"steps":{"signin":true,"folders":false,"connection":true,"attachment":false},"folderSet":{"identified":0,"exclusions":0,"folderLimit":0,"exclusionLimit":0,"addLimit":0,"commandsReady":false,"commandChoices":[]}}}`)
	if asked, _ := owner.asked[0].(settingscap.Left); asked.Withheld || asked.Unanswered != nil {
		t.Fatalf("a bare publication: %+v", asked)
	}
	call(t, methods, publishing, "left", `{"withheld":true,"barrier":{"engine":2,"order":9},"unanswered":[{"kind":"commands","now":"n","revision":"1","input":"{}"},{"kind":"visitStep","now":"","input":"[]"}]}`)
	asked, _ := owner.asked[1].(settingscap.Left)
	if !asked.Withheld || asked.Barrier == nil || *asked.Barrier != (request.Barrier{
		Engine: 2,
		Order:  9,
	}) || len(asked.Unanswered) != 2 || asked.Unanswered[0].Kind != "commands" || asked.Unanswered[0].Now != "n" ||
		string(asked.Unanswered[0].Input) != `{}` || asked.Unanswered[1].Kind != "visitStep" || string(asked.Unanswered[1].Input) != `[]` {
		t.Fatalf("what was left open: %+v", asked)
	}
}

func TestTheOriginalCommandIsReadAsEvidence(t *testing.T) {
	owner := &recorder{outcome: settingscap.Outcome{
		Status:     settingscap.Done,
		Document:   small(),
		Assessment: described,
		Sequence:   5,
		Served:     granted(),
	}}
	methods := served(t, owner)
	call(t, methods, publishing, "evidence", `{"operations":[{"operationId":"first","engine":1,"sent":1,"change":{"command":"{\"kind\":\"computer.update-commands\",\"commands\":\"none\"}","change":{"kind":"commands","now":"n","input":"{\"commands\":\"none\"}"}},"receipt":{"answered":2,"status":"unknown"}}]}`)
	cmd := owner.asked[0].(settingscap.Left)
	if len(cmd.Operations) != 1 || cmd.Operations[0].Change.Kind != "commands" || cmd.Operations[0].Receipt.Status != "unknown" {
		t.Fatal(cmd)
	}
	if left, unknown := request.Outstanding(cmd.Operations, nil); unknown || len(left) != 1 {
		t.Fatal(left, unknown)
	}
}

func TestUnsettledGuideAdmissionIsAnAnswer(t *testing.T) {
	owner := &recorder{outcome: settingscap.Outcome{
		Status:     settingscap.Done,
		Document:   small(),
		Assessment: described,
		Sequence:   5,
		Served:     granted(),
	}}
	methods := served(t, owner)
	call(t, methods, publishing, "grant", `{"operations":[{"operationId":"operation","engine":1,"sent":1,
		"guide":{"operationId":"operation","workspaceId":"folder","generation":"1","connectorGeneration":"1","folderIds":["folder"],"buildId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","credential":"missing","previousCommands":"none","commands":"workspace","commandGeneration":"7"},
		"receipt":{"answered":2,"status":"done","guide":{"status":"done","operationId":"operation","state":"unknown","code":"SETTINGS_WRITE_FAILED","workspaceId":"folder","reconnected":false,"leftStopped":false,"saved":false}}}]}`)
	cmd := owner.asked[0].(settingscap.Left)
	if g := cmd.Operations[0].Guide; g == nil || g.CommandGeneration == nil || *g.CommandGeneration != 7 {
		t.Fatal(g)
	}
	answer := cmd.Operations[0].Receipt.Guide
	if answer == nil || answer.WorkspaceID != "folder" || answer.Code != "SETTINGS_WRITE_FAILED" || answer.State != "unknown" {
		t.Fatal(answer)
	}
	if left, unknown := request.Outstanding(cmd.Operations, nil); unknown || len(left) != 0 {
		t.Fatal(left, unknown)
	}
}

func TestPublicationRejectsContradictoryEvidenceEvenWithASavedReceipt(t *testing.T) {
	owner := &recorder{outcome: settingscap.Outcome{
		Status:     settingscap.Done,
		Document:   small(),
		Assessment: described,
		Sequence:   5,
		Served:     granted(),
	}}
	methods := served(t, owner)
	for i, body := range []string{
		`{"command":"{\"kind\":\"computer.update-commands\"}","change":{"kind":"commands","now":"n","input":"{\"commands\":\"none\"}"}}`,
		`{"command":"{\"kind\":\"computer.add-workspace\",\"selectionId\":\"a\"}","add":{"selectionId":"b"}}`,
		`{"command":"{\"kind\":\"computer.verify-workspace\",\"workspaceId\":\"a\"}","verify":{"workspaceId":"b"}}`,
		`{"command":"{\"kind\":\"host.select-discovered-codex\",\"path\":\"/a\"}","codex":{"path":"/b","expected":{"canonicalPath":"/b","sha256":"x"}}}`,
	} {
		message := `{"operations":[{"operationId":"first","engine":1,"sent":1,"change":` + body + `,"receipt":{"answered":2,"status":"done","withheld":false}}]}`
		call(t, methods, publishing, "conflict"+strconv.Itoa(i), message)
		cmd := owner.asked[i].(settingscap.Left)
		if _, unknown := request.Outstanding(cmd.Operations, nil); !unknown {
			t.Fatal(body)
		}
	}
}
