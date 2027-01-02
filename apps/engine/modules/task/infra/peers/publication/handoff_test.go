package publication

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestHandoffGrantsAreLocalToTheirLaunch(t *testing.T) {
	first := (Client{}).Handoff("host", task.HandoffRights{
		See:    true,
		Create: true,
	}, nil, nil, nil)
	second := (Client{}).Handoff("", task.HandoffRights{}, nil, nil, nil)
	if !first.See || !first.Create || first.Control || first.HostID != "host" || second.See || second.Create || second.Control || first.Retained == nil || first.Retained == second.Retained {
		t.Fatal(first, second)
	}
}
