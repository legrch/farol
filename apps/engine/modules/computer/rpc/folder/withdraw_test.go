package folder

import (
	"reflect"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
)

func TestWithdrawAnswersWhatItFound(t *testing.T) {
	owner := &recorder{outcome: service.Outcome{Status: service.Done}, facts: told}
	answers(t, call(t, served(t, owner), "computer.folder.withdraw", "one", `{}`), `{"status":"done",`+shownState+
		`,"settled":true,"drifts":["different-object"],"vanished":1,"withdrawn":true,"unmeasured":[]}`)
	if !reflect.DeepEqual(owner.calls, []any{service.WithdrawCommand{Facts: told}}) {
		t.Fatalf("%#v", owner.calls)
	}
}
