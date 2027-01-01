package client

import "github.com/legrch/farol/apps/engine/modules/task/domain/policy"

// TaskModelPolicyDecoder rejects unknown/duplicate keys, malformed Unicode,
// non-object requests and explicit null optional fields. Empty policy bytes or
// JSON null return nil, nil. Implementations are deterministic and concurrency
// safe, perform no IO and retain no input. Returned values belong to the caller.
// Trusted composition supplies valid, non-panicking values, never typed nils.
type TaskModelPolicyDecoder interface {
	DecodePolicy([]byte) (*policy.Policy, error)
	DecodeSelection([]byte) (policy.Request, error)
}

// TaskModelPolicyDigester returns the lowercase SHA-256 identity of one complete
// validated policy. Equal policies have one identity, independent of map order.
// Implementations are deterministic and concurrency safe, perform no IO, retain
// no input and do not change it. The application validates the returned digest
// shape. Trusted composition supplies valid, non-panicking values, never typed
// nils.
type TaskModelPolicyDigester interface {
	Digest(policy.Policy) (string, error)
}
