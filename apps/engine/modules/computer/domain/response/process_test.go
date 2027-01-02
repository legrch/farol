package response

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestProcess(t *testing.T) {
	const result, cancelled, started = "ComputerConnectorProcessResult", "ComputerConnectorProcessCancelled", "ComputerConnectorProcessStarted"
	look := call(t, "", `{"operationId":"op","handle":"h","stdoutOffset":"0","stderrOffset":"0"}`)
	const own = `"execution":{"ownerId":"o","taskId":"t"},"callId":"call","operationId":"op","handle":"h"`
	const ended = `{` + own + `,"stdoutBase64":"YQ==","stdoutOffset":"0","stdoutNext":"1","stdoutBytes":"1","stderrBase64":"","stderrOffset":"0","stderrNext":"0","stderrBytes":"0",` +
		`"state":"terminal","rootState":"exited","rootWaited":true,"exitCode":0,"exitSignal":0,"groupCleanup":"confirmed","descendantCleanup":"confirmed","outputDrained":true}`
	at := func(replaced ...string) Verdict {
		return Process(look, ok(t, strings.NewReplacer(replaced...).Replace(ended)), result, every)
	}
	bad := "unknown " + invalidProcess
	start, cancel := call(t, "op", `{}`), call(t, "stop", `{"operationId":"op","handle":"h"}`)
	stop := func(operation, status string) Verdict {
		return Process(cancel, ok(t, `{`+own+`,"cancelOperationId":"`+operation+`","status":"`+status+`"}`), cancelled, every)
	}
	verdicts(t, cases{
		"ended":                      {at(), "ok"},
		"by a signal":                {at(`"exitCode":0,`, ``, `"exitSignal":0`, `"exitSignal":9`), "ok"},
		"by both":                    {at(`"exitSignal":0`, `"exitSignal":9`), bad},
		"by neither":                 {at(`"exitCode":0,`, ``), bad},
		"another call":               {at(`"callId":"call"`, `"callId":"x"`), bad},
		"another handle":             {at(`"handle":"h"`, `"handle":"x"`), bad},
		"loose base64":               {at(`YQ==`, `YR==`), bad},
		"another offset":             {at(`"stdoutOffset":"0","stdoutNext":"1","stdoutBytes":"1"`, `"stdoutOffset":"1","stdoutNext":"2","stdoutBytes":"2"`), bad},
		"a gap":                      {at(`"stdoutNext":"1"`, `"stdoutNext":"2"`, `"stdoutBytes":"1"`, `"stdoutBytes":"2"`), bad},
		"too much":                   {at(`"stdoutBytes":"1"`, `"stdoutBytes":"4194304"`, `"stderrBytes":"0"`, `"stderrBytes":"1"`), bad},
		"ended, group pending":       {at(`"groupCleanup":"confirmed"`, `"groupCleanup":"pending"`), bad},
		"ended, group unverified":    {at(`"groupCleanup":"confirmed"`, `"groupCleanup":"unverified"`), bad},
		"exited, group unverified":   {at(`"groupCleanup":"confirmed"`, `"groupCleanup":"unverified"`, `"terminal"`, `"exited","supervisorState":"exited"`), "ok"},
		"running, supervisor exited": {at(`"terminal"`, `"running","supervisorState":"exited"`), bad},
		"running, supervised":        {at(`"terminal"`, `"running","supervisorState":"running"`), "ok"},
		"unknown":                    {at(`"terminal"`, `"unknown"`), "unknown PROCESS_OBSERVATION_UNKNOWN"},
		"a state of no name":         {at(`"terminal"`, `"other"`), bad},
		"started":                    {Process(start, ok(t, `{`+own+`}`), started, every), "ok"},
		"another started":            {Process(call(t, "oq", `{}`), ok(t, `{`+own+`}`), started, every), bad},
		"cancelled":                  {stop("stop", "requested"), "ok"},
		"another cancelled":          {stop("other", "requested"), bad},
		"cancel unknown":             {stop("stop", "unknown"), "unknown PROCESS_CANCEL_UNKNOWN"},
		"refused": {Process(start, Reply{
			Status: "refused",
			Code:   "X",
		}, started, every), "refused X"},
		"refused with data": {Process(start, Reply{
			Status: "refused",
			Code:   "X",
			Held:   true,
			Data:   document.New(),
		}, started, every), bad},
	})
	for _, reason := range []string{
		"admission_policy", "confinement_policy", "executable_integrity", "workspace_root_identity", "cwd_fence",
		"directory_policy", "filesystem_policy", "runtime_integrity", "helper_preflight", "unclassified",
		"", "future", "/private/path",
	} {
		want := reason
		if reason == "" || reason == "future" || reason == "/private/path" {
			want = "unclassified"
		}
		got := Process(start, Reply{
			Status:              "refused",
			Code:                "PROCESS_NATIVE_REFUSED",
			NativeRefusalReason: reason,
		}, started, every)
		if got.NativeRefusalReason != want {
			t.Errorf("%q: %q", reason, got.NativeRefusalReason)
		}
	}
	if got := Process(start, Reply{
		Status:              "refused",
		Code:                "X",
		NativeRefusalReason: "cwd_fence",
	}, started, every); got.NativeRefusalReason != "" {
		t.Error("a reason beside another code")
	}
}
