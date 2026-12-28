package connector

import (
	"context"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The workspace request shape is not the catalogue request shape.
func TestTheRequestOfAFolderIsNoneOfTheCatalogue(t *testing.T) {
	methods := served(t, sessionDouble{}, slotHandle{name: "published"})
	out, err := methods["computer.connector.catalogueverify"].Handle(context.Background(), envelope.Request{Body: sessionJSON(t, "ComputerConnectorVerify", wire.ComputerConnectorVerify{Challenge: "challenge", WorkspaceId: "work", CallId: "call"})})
	requireInvalid(t, "crossed shape", out, err)
}
