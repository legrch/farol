package resume

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestTheConnectionIsAnsweredByTheResumeOwner(t *testing.T) {
	ctx := context.Background()
	w := compose(t, ready())
	connection := Connection{Owner: w.service}
	outcome, err := connection.Launch(ctx, capability.ConnectionLaunch(launching()))
	if err != nil || outcome == "" {
		t.Fatal(outcome, err)
	}
	w.idle()
	// Nothing was ended for a change, so nothing is given back.
	if refusal := connection.GivesBack(); refusal != connector.RefusedStart {
		t.Fatal(refusal)
	}
	if check, restoring := connection.View(ctx); check == connector.FailedFolder || restoring {
		t.Fatal(check, restoring)
	}
	if err := connection.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	connection.Stopped(capability.StopRecord(0))
	if err := connection.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
