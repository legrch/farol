package codec

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
)

func TestInferenceIntentBytes(t *testing.T) {
	model := inference.ModelSelection{Slug: "slug", Effort: "effort", CapabilityEvidence: "evidence", CatalogueEpoch: 1}
	binding := inference.Binding{OperationID: "operation", ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session",
		Selection: inference.Selection{Backend: "kind", Account: inference.AccountIdentity{Issuer: "issuer", Subject: "subject", ClientID: "client", HostID: "host", Epoch: 2}, ConsentID: "consent", ConsentRevision: 3, Model: model},
		Context:   inference.ContextSelection{CheckpointID: "checkpoint", InputHash: "hash", EstimatedTokens: 4, TokenLimit: 5}, DeadlineMillis: 6}
	request := inference.Dispatch{Model: model, Input: []inference.InputItem{{Kind: "item", Role: "role", Content: "<content>", CallID: "call", Name: "name", Arguments: "arguments"}}, DeadlineMillis: 7}
	const selected = `{"Slug":"slug","Effort":"effort","CapabilityEvidence":"evidence","CatalogueEpoch":1}`
	const want = `{"Binding":{"OperationID":"operation","ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","Selection":{"Backend":"kind","Account":{"Issuer":"issuer","Subject":"subject","ClientID":"client","HostID":"host","Epoch":2},"ConsentID":"consent","ConsentRevision":3,"Model":` + selected + `},"Context":{"CheckpointID":"checkpoint","InputHash":"hash","EstimatedTokens":4,"TokenLimit":5},"DeadlineMillis":6},"Request":{"Model":` + selected + `,"Input":[{"Kind":"item","Role":"role","Content":"\u003ccontent\u003e","CallID":"call","Name":"name","Arguments":"arguments"}],"DeadlineMillis":7}}`
	if raw, err := (Inference{}).Intent(binding, request); err != nil || string(raw) != want {
		t.Fatalf("changed bytes: %v\n got %s", err, raw)
	}
}
