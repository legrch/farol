package settings

import (
	"strings"
	"testing"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/pkg/envelope"
)

// An effect's operation identity is spent before the effect, for every method that
// has one. A repeated one reaches no owner and is refused under its own code, which
// says nothing about what the first did.
func TestAnEffectIsAdmittedOnce(t *testing.T) {
	owner := &recorder{outcome: settingscap.Outcome{
		Status:     settingscap.Done,
		Document:   small(),
		Assessment: described,
		Sequence:   3,
		Served:     none,
	}}
	methods := served(t, owner)
	for _, method := range []string{changing, publishing} {
		operation := "once-" + method
		if out := call(t, methods, method, operation, bodies()[method]); out.Status != "ok" {
			t.Fatal(method, out)
		}
		owner.asked = nil
		if out := call(t, methods, method, operation, bodies()[method]); out.Status != "refused" || out.Code != "settings_document_repeated" ||
			out.Data != nil || len(owner.asked) != 0 {
			t.Fatal("repeated", method, out, owner.asked)
		}
		// It is spent before the body is looked at, and one that is no ID is refused.
		call(t, methods, method, "odd-"+method, `{`)
		if out := call(t, methods, method, "odd-"+method, bodies()[method]); out.Code != "settings_document_repeated" {
			t.Fatal("after an odd body", method, out)
		}
		if out := call(t, methods, method, strings.Repeat("x", 4096), bodies()[method]); out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatal("an odd operation", method, out)
		}
	}
}

// The second arrives while the first is still at work.
func TestARepeatedEffectDoesNotWaitForTheFirst(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	owner := &recorder{
		outcome: settingscap.Outcome{
			Status:     settingscap.Done,
			Document:   small(),
			Assessment: described,
			Sequence:   2,
			Served:     none,
		},
		begun: func() { close(entered); <-release },
	}
	methods := served(t, owner)
	first := make(chan *envelope.Outcome)
	go func() {
		out, _ := methods[publishing].Handle(t.Context(), envelope.Request{
			RequestID:   "first",
			OperationID: "once",
			Body:        []byte(`{}`),
		})
		first <- out
	}()
	<-entered
	second := call(t, methods, publishing, "once", `{}`)
	close(release)
	if out := <-first; out == nil || out.Status != "ok" || second.Code != "settings_document_repeated" || len(owner.asked) != 1 {
		t.Fatal(out, second, owner.asked)
	}
}
