package settings

import (
	"testing"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

func TestAChangeIsAskedAsItCame(t *testing.T) {
	owner := &recorder{outcome: settingscap.Outcome{
		Status:     settingscap.Done,
		Document:   small(),
		Assessment: described,
		Sequence:   3,
		Served:     none,
	}}
	methods := served(t, owner)
	answers(t, call(t, methods, changing, "one", `{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}`),
		`{"status":"done","state":{"sequence":"3","document":"`+encoded+`","served":"none",`+assessmentJSON+`,"steps":{"signin":false,"folders":false,"connection":false,"attachment":false},"folderSet":{"identified":0,"exclusions":0,"folderLimit":0,"exclusionLimit":0,"addLimit":0,"commandsReady":false,"commandChoices":[]}}}`)
	asked, _ := owner.asked[0].(request.Asked)
	if asked.Kind != "visitStep" || asked.Now != "" || string(asked.Input) != `{"step":"chatgpt"}` || asked.Revision != nil {
		t.Fatalf("%+v", asked)
	}
	// The input is its own bytes, however the frame spelled them.
	owner.outcome = settingscap.Outcome{
		Status:        settingscap.Unknown,
		Code:          "SETTINGS_WRITE_FAILED",
		Sequence:      18446744073709551615,
		SourceChanged: true,
		Error:         "SETTINGS_CORRUPT",
		Held:          "SETTINGS_SAVED_ACCESS_HELD",
		Withheld:      true,
		Served:        granted(),
	}
	answers(t, call(t, methods, changing, "two", `{"kind":"general","now":"n","revision":"18446744073709551615","input":"{ \"a\":\"<\u00e9>\\u00e9\"}"}`),
		`{"status":"unknown","code":"SETTINGS_WRITE_FAILED","sourceChanged":true,"state":{"sequence":"18446744073709551615",`+
			`"error":"SETTINGS_CORRUPT","held":"SETTINGS_SAVED_ACCESS_HELD","withheld":true,"served":"granted",`+publication+`}}`)
	asked, _ = owner.asked[1].(request.Asked)
	if asked.Now != "n" || *asked.Revision != 18446744073709551615 || string(asked.Input) != `{ "a":"<é>\u00e9"}` {
		t.Fatalf("%+v %s", asked, asked.Input)
	}
	owner.outcome = settingscap.Outcome{
		Status: settingscap.Refused,
		Code:   "SETTINGS_INPUT_INVALID",
		Error:  "SETTINGS_UNAVAILABLE",
		Served: none,
	}
	answers(t, call(t, methods, changing, "three", bodies()[changing]),
		`{"status":"refused","code":"SETTINGS_INPUT_INVALID","state":{"sequence":"0","error":"SETTINGS_UNAVAILABLE","served":"none"}}`)
}
