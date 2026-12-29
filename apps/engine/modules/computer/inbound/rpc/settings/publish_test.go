package settings

import (
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

func TestAPublicationIsAskedWithWhatTheCallCarries(t *testing.T) {
	owner := &recorder{outcome: service.Outcome{Status: service.Done, Document: small(), Sequence: 5, Served: granted()}}
	methods := served(t, owner)
	answers(t, call(t, methods, publishing, "bare", `{}`),
		`{"status":"done","state":{"sequence":"5","document":"`+encoded+`","served":"granted",`+publication+`}}`)
	if asked, _ := owner.asked[0].(service.PublishCommand); asked.Withheld || asked.Unanswered != nil {
		t.Fatalf("a bare publication: %+v", asked)
	}
	call(t, methods, publishing, "left", `{"withheld":true,"unanswered":[{"kind":"commands","now":"n","revision":"1","input":"{}"},{"kind":"visitStep","now":"","input":"[]"}]}`)
	asked, _ := owner.asked[1].(service.PublishCommand)
	if !asked.Withheld || len(asked.Unanswered) != 2 || asked.Unanswered[0].Kind != "commands" || asked.Unanswered[0].Now != "n" ||
		string(asked.Unanswered[0].Input) != `{}` || asked.Unanswered[1].Kind != "visitStep" || string(asked.Unanswered[1].Input) != `[]` {
		t.Fatalf("what was left open: %+v", asked)
	}
}

func TestTheOriginalCommandIsReadAsEvidence(t *testing.T) {
	owner := &recorder{outcome: service.Outcome{Status: service.Done, Document: small(), Sequence: 5, Served: granted()}}
	methods := served(t, owner)
	call(t, methods, publishing, "evidence", `{"operations":[{"operationId":"first","engine":1,"sent":1,"change":{"command":"{\"kind\":\"computer.update-commands\"}","change":{"kind":"commands","now":"n","input":"{\"commands\":\"none\"}"}},"receipt":{"answered":2,"status":"unknown"}}]}`)
	cmd := owner.asked[0].(service.PublishCommand)
	if len(cmd.Operations) != 1 || cmd.Operations[0].Change.Kind != "commands" || cmd.Operations[0].Receipt.Status != "unknown" {
		t.Fatal(cmd)
	}
	if left, unknown := request.Outstanding(cmd.Operations, false); unknown || len(left) != 1 {
		t.Fatal(left, unknown)
	}
}
