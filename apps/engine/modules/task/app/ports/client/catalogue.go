package client

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// TaskModelCatalogueDecoder rejects unknown/duplicate keys, malformed Unicode,
// null/missing required fields and trailing values. Catalogue input is limited
// to one MiB including whitespace, narrower than an already parsed JS value.
// ModelOrder returns actual models-object keys in source order, after the
// caller validates the complete policy. Implementations perform no IO, are
// concurrency safe, retain no input, and return caller-owned values. Trusted
// composition supplies non-panicking adapters, never typed nils.
type TaskModelCatalogueDecoder interface {
	DecodeCatalogue([]byte) (codex.RuntimeCatalogue, error)
	ModelOrder(ModelOrderParams) ([]string, error)
}

type ModelOrderParams struct {
	ConfigJSON []byte
	Harness    string
}
