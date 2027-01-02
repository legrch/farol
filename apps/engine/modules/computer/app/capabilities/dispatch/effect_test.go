package dispatch

import (
	"context"
	"strconv"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestAnEffectIsRememberedUnlessItWasRefused(t *testing.T) {
	session, e, _ := started(t)
	send := func(operation, status string) bool {
		w := &work{
			effect:    true,
			operation: operation,
			run: func(context.Context, capabilityport.ToolAttempt) *document.Object {
				return said(status, "")
			},
		}
		pass(session, e, w, nil)
		return w.resent
	}
	if send("a", "refused") || send("a", "ok") || !send("a", "refused") || !send("a", "ok") || send("b", "ok") {
		t.Fatal("resent is wrong")
	}
	for i := range remembered {
		send("more "+strconv.Itoa(i), "ok")
	}
	if send("a", "ok") || len(session.sent) != remembered || len(session.order) != remembered {
		t.Fatal("not bounded", len(session.sent), len(session.order))
	}
}
