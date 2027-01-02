package write

import (
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestIdentityIsReadWhenCalled(t *testing.T) {
	owner := "first"
	c := New(Deps{Identity: identityStub(func() clientport.ConnectorIdentity { return clientport.ConnectorIdentity{OwnerID: owner} })})
	owner = "later"
	if c.Identity().OwnerID != "later" {
		t.Fatal(c.Identity())
	}
}
