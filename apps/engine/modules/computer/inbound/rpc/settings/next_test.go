package settings

import (
	"strconv"
	"testing"
	"time"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/pkg/exchange"
)

func TestTheNextStateIsAskedUntilTheDeadline(t *testing.T) {
	owner := &recorder{next: settingscap.Awaited{Shown: settingscap.Shown{
		Document:   small(),
		Assessment: described,
		Sequence:   6,
		Served:     none,
	}}}
	methods := served(t, owner)
	until := time.Now().Add(10 * time.Second).UnixMilli()
	deadline := strconv.FormatInt(until, 10)
	answers(t, call(t, methods, observation, "", `{"after":"5","deadlineMillis":"`+deadline+`"}`), `{"sequence":"6","document":"`+encoded+`","served":"none",`+assessmentJSON+`,"steps":{"signin":false,"folders":false,"connection":false,"attachment":false},"folderSet":{"identified":0,"exclusions":0,"folderLimit":0,"exclusionLimit":0,"addLimit":0,"commandsReady":false,"commandChoices":[]}}`)
	if owner.until.UnixMilli() != until || owner.asked[0] != (awaited{after: 5}) {
		t.Fatal(owner.until, owner.asked)
	}
	answers(t, call(t, methods, observation, "", `{"after":"5","settled":true,"deadlineMillis":"`+deadline+`"}`),
		`{"sequence":"6","document":"`+encoded+`","served":"none",`+assessmentJSON+`,"steps":{"signin":false,"folders":false,"connection":false,"attachment":false},"folderSet":{"identified":0,"exclusions":0,"folderLimit":0,"exclusionLimit":0,"addLimit":0,"commandsReady":false,"commandChoices":[]}}`)
	if owner.asked[1] != (awaited{5, true}) {
		t.Fatal(owner.asked)
	}
	far := strconv.FormatInt(time.Now().Add(exchange.MaxWait+time.Minute).UnixMilli(), 10)
	for _, odd := range []string{"1", far} {
		if out := call(t, methods, observation, "", `{"after":"0","deadlineMillis":"`+odd+`"}`); out.Status != "refused" || out.Code != "invalid_ingress_request" || len(owner.asked) != 2 {
			t.Fatal(odd, out)
		}
	}
}

func TestAStateThatThereIsNotIsSaidWithItsCode(t *testing.T) {
	for code, next := range map[string]settingscap.Awaited{
		"settings_document_quiet":     {Quiet: true},
		"settings_document_unsettled": {Unsettled: true},
	} {
		if out := call(t, served(t, &recorder{next: next}), observation, "", bodies()[observation]); out.Status != "unavailable" || out.Code != code || out.Data != nil {
			t.Error(code, out)
		}
	}
}
