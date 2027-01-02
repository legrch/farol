package process

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestAuthorizeHoldsAFullCommandToTheCurrentLease(t *testing.T) {
	for _, fault := range []string{"none", "owner", "scope", "lifetime", "withdrawn"} {
		t.Run(fault, func(t *testing.T) {
			s, c, original, _, _ := setup(t)
			read := readAuthority(c, original)
			fullGrant(read)
			current := connected(s, read)
			switch fault {
			case "owner":
				current.selected.OwnerID = "other"
			case "scope":
				current.selected.ComputerID = ""
			case "lifetime":
				read.deadline = c.now.Add(authority.OrdinaryExecutionLifetime + time.Millisecond)
			case "withdrawn":
				read.a.Commands = authority.WorkspaceCommands
			}
			inspected := 0
			err := New(Deps{Clock: currentClockStub(func() clock.Clock { return c })}).Authorize(context.Background(), capabilityport.AuthorizeParams{
				Reader:  current,
				Inspect: func() error { inspected++; return nil },
			})
			if fault == "none" {
				if err != nil || inspected != 1 {
					t.Fatal("full command refused", err, inspected)
				}
				return
			}
			if err == nil || inspected != 0 {
				t.Fatal("inspected without authority", err, inspected)
			}
			if (fault == "owner" || fault == "scope" || fault == "lifetime") && failureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
				t.Fatal(err)
			}
		})
	}
}
