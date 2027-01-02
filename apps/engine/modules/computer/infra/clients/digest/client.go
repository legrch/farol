// Package digest makes the digests of the connector's records and publications.
package digest

import (
	"encoding/json"

	digestdomain "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Client makes the digests of the connector's evidence and of a published
// approval. The desktop and a stored journal compare them across versions, so
// the records below are frozen here, apart from the generated wire: the same
// members, in the same order.
type Client struct{}

var (
	_ capabilityport.CloseDigester = Client{}
	_ clientport.PublicationCodec  = Client{}
)

type bindingRecord struct {
	BuildID             string `json:"buildId"`
	ProfileID           string `json:"profileId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	ConnectorGeneration string `json:"connectorGeneration"`
}

// digested is the hexadecimal SHA-256 of a record's JSON.
func digested(record any) (string, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	return digestdomain.Of(raw), nil
}
