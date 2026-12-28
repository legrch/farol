package settings

import (
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
)

func TestAPublicationIsAskedWithWhatTheCallCarries(t *testing.T) {
	owner := &recorder{outcome: service.Outcome{Status: service.Done, Document: small(), Sequence: 5, Served: granted()}}
	methods := served(t, owner)
	answers(t, call(t, methods, publishing, "bare", `{}`),
		`{"status":"done","state":{"sequence":"5","document":"`+encoded+`","served":"granted",`+publication+`}}`)
	if asked, _ := owner.asked[0].(service.PublishCommand); asked.Withheld || asked.Unanswered != nil || asked.Measured != nil {
		t.Fatalf("a bare publication: %+v", asked)
	}
	call(t, methods, publishing, "left", `{"withheld":true,"unanswered":[{"kind":"commands","now":"n","revision":"1","input":"{}"},{"kind":"visitStep","now":"","input":"[]"}]}`)
	asked, _ := owner.asked[1].(service.PublishCommand)
	if !asked.Withheld || asked.Measured != nil || len(asked.Unanswered) != 2 || asked.Unanswered[0].Kind != "commands" || asked.Unanswered[0].Now != "n" ||
		string(asked.Unanswered[0].Input) != `{}` || asked.Unanswered[1].Kind != "visitStep" || string(asked.Unanswered[1].Input) != `[]` {
		t.Fatalf("what was left open: %+v", asked)
	}
	// An empty measurement is one all the same: nothing is published for it.
	for operation, measured := range map[string]string{"measured": `{"a":1}`, "empty": ""} {
		owner.asked = nil
		call(t, methods, publishing, operation, `{"measured":`+map[bool]string{true: `""`, false: `"{\"a\":1}"`}[measured == ""]+`}`)
		if asked, _ := owner.asked[0].(service.PublishCommand); asked.Measured == nil || string(asked.Measured) != measured {
			t.Fatalf("%s: %+v", operation, asked)
		}
	}
}
