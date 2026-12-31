package write

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestIdentityIsReadWhenCalled(t *testing.T) {
	owner := "first"
	c := New(Dependencies{Identity: func() client.ConnectorIdentity { return client.ConnectorIdentity{OwnerID: owner} }})
	owner = "later"
	if c.Identity().OwnerID != "later" {
		t.Fatal(c.Identity())
	}
}
