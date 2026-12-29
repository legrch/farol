package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// An update's Stop that withdraws the owner's Connect is no word of his: Connect
// stays his last one, and ends the hold, unless he disconnects after it.
func TestAnUpdateThatWithdrewAConnectLeavesNoHold(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		since []Stopper
		want  connector.StopRecord
	}{
		"an update's Stop":                {[]Stopper{Update}, 0},
		"an update's, and his after that": {[]Stopper{Update, Owner}, connector.StopUnsaved},
		"his, and an update's after that": {[]Stopper{Owner, Update}, connector.StopUnsaved},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Refused, starting: make(chan struct{}),
				lateAfter: make(chan struct{}), late: &capability.ConnectionAnswer{Status: Unknown, Code: "S"}}
			s := serve(t, w)
			ended := make(chan error, 1)
			go func() { _, err := s.Start(ctx, StartCommand{}); ended <- err }()
			<-w.starting
			for _, by := range row.since {
				if _, err := s.Stop(ctx, StopCommand{By: by}); err != nil {
					t.Fatal(err)
				}
			}
			// The resume holds since a Disconnect before all of it.
			w.set(func() { w.record = connector.StopUnsaved })
			close(w.lateAfter)
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			w.told(t, row.want)
		})
	}
}
