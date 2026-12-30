package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestIdentityOfLeavesGenerationToTheStore(t *testing.T) {
	id := IdentityOf(authority.PublicationIdentity{ProfileID: "p", OwnerID: "o", ComputerID: "c"})
	if id != (Identity{OwnerID: "o", ProfileID: "p", ComputerID: "c"}) {
		t.Fatal(id)
	}
}
