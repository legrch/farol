package check

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"testing"
)

func TestAcknowledgementBelongsToOneDispatch(t *testing.T) {
	scope := Scope{Mode: Status, CheckID: "id", AttachmentDigest: "proof", RuntimeID: "runtime"}
	a := Armed{ParentID: "parent", Scope: scope, Expected: scope.CheckID}
	if a.RecordSend("other", scope) || a.Observe(true, nil) != nil || a.Confirmed("proof") {
		t.Fatal(a)
	}
	if !a.RecordSend("parent", scope) || a.Observe(false, nil) != nil || a.Observe(true, nil) == nil || !a.Confirmed("proof") || a.Confirmed("other") {
		t.Fatal(a)
	}
	if a.Retire("parent", scope, wire.Binding{}) || !a.Retire("parent", scope, wire.Binding{RuntimeID: "runtime"}) || a != (Armed{}) {
		t.Fatal(a)
	}
}
