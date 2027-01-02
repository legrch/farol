package policy

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

// The configured-policy identity: the exact hash input and its digest. A
// restricted alphabet keeps every string free of JSON escapes.
func TestIdentityGoldenDigest(t *testing.T) {
	effort := "medium"
	configured := policy.Policy{
		DefaultHarness: "codex",
		Harnesses: map[string]policy.Harness{
			"codex": {
				DefaultModel: "small",
				Models: map[string]policy.Model{
					"small":       {Model: "fixture/small", DefaultEffort: &effort},
					"plain":       {Model: "fixture/plain"},
					"constructor": {Model: "fixture/own"},
				},
			},
			"future": {DefaultModel: "small", Models: map[string]policy.Model{"small": {Model: "fixture/future"}}},
		},
	}
	const input = `["farol-task-policy/1","codex",[["codex","small",[["constructor","fixture/own",null],["plain","fixture/plain",null],["small","fixture/small","medium"]]],["future","small",[["small","fixture/future",null]]]]]`
	raw, err := canonicalPolicy(configured)
	got, digestErr := (SHA256Digester{}).Digest(configured)
	if err != nil || digestErr != nil || string(raw) != input || got != "d9d45d1c556d92281ebe6e2f6e5c8fe2a00b906a7591772c364061c1d34960e1" {
		t.Fatalf("changed bytes: PolicySHA %s\n%s %v %v", got, raw, err, digestErr)
	}
}
