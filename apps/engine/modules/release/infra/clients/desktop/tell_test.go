package desktop

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestTell(t *testing.T) {
	c := &connection{}
	c.Tell(update.Status{State: update.Idle})
	c.Tell(update.Status{
		State:   update.Ready,
		Version: "1.0.1",
	})
	c.Tell(update.Status{
		State:   update.Ready,
		Version: "invalid",
	})
	var lines []string
	detach := c.connect(func(line []byte) {
		lines = append(lines, string(line))
	})
	defer detach()
	if len(lines) != 1 || lines[0] != `{"schema":"farol.desktop-update/1","state":"ready","version":"1.0.1"}`+"\n" {
		t.Fatalf("initial statuses %q", lines)
	}
}

func TestTellNobodyTakesAnyStatus(t *testing.T) {
	TellNobody(update.Status{State: update.Idle})
}
