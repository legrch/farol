package connector

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

type closeRecord struct {
	Recovery string        `json:"recovery,omitempty"`
	Binding  bindingRecord `json:"binding"`
	Closed   bool          `json:"closed"`
}

// CloseDigest digests the receipt of one close: a receipt is of a close that
// was made.
func (Digest) CloseDigest(r connector.CloseReceipt) (string, error) {
	return digested(closeOf(r))
}

func closeOf(r connector.CloseReceipt) closeRecord {
	return closeRecord{
		Recovery: r.Recovery,
		Binding:  bindingRecord(r.Binding),
		Closed:   true,
	}
}
