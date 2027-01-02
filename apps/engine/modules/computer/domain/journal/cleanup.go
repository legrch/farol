package journal

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Removal is what the cleanup acknowledgement of a stop records. A stop removes
// no file of the connector: the roots and the prior digest are those of builds
// that certified the removal of a verification receipt.
type Removal struct {
	ParentOperationID string
	EffectID          string
	RootDevice        string
	RootInode         string
	// Prior is the digest of the receipt that was there, empty where none was.
	Prior string
}

// Digest is what the cleanup acknowledgement records, over the desktop's text.
func (r Removal) Digest() string {
	var prior any
	if r.Prior != "" {
		prior = r.Prior
	}
	return digest.Of(document.Compact(document.New(
		document.Pair{
			Key:   "schema",
			Value: 1.0,
		},
		document.Pair{
			Key:   "parentOperationId",
			Value: r.ParentOperationID,
		},
		document.Pair{
			Key:   "effectId",
			Value: r.EffectID,
		},
		document.Pair{
			Key:   "rootDevice",
			Value: r.RootDevice,
		},
		document.Pair{
			Key:   "rootInode",
			Value: r.RootInode,
		},
		document.Pair{
			Key:   "priorReceiptDigest",
			Value: prior,
		},
		document.Pair{
			Key:   "readback",
			Value: "verified-absent",
		},
	)))
}
