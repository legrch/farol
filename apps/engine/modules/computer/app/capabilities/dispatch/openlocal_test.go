package dispatch

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

type refusedLaunch struct{}

func (refusedLaunch) Current(context.Context) (client.MemberLaunch, error) {
	return client.MemberLaunch{}, errStep
}

func TestOpenLocalHidesTheReasonForARefusal(t *testing.T) {
	for _, local := range []client.LocalLaunch{nil, refusedLaunch{}} {
		e, _, opener := opening(t, "")
		opener.dependencies.Local = local
		session, err := opener.OpenLocal(context.Background())
		if session != nil || err != client.ErrNoLaunch || e.joined != "" {
			t.Fatal(session, err, e.joined)
		}
	}
}
