//go:build darwin || linux

package session

import (
	"strings"
	"testing"
)

func TestLeaseRequiresHexadecimalOnlyForTheProcessInstance(t *testing.T) {
	lease := Lease{
		ProcessID:         53,
		ProcessInstanceID: strings.Repeat("a", 32),
		Token:             strings.Repeat("Z", 32),
	}
	value := parsed(t, string(must(EncodeLease(lease))(t)))
	if got, err := DecodeLease(value); err != nil || got != lease {
		t.Fatal(got, err)
	}
	lease.ProcessInstanceID = strings.ToUpper(lease.ProcessInstanceID)
	if _, err := DecodeLease(parsed(t, string(must(EncodeLease(lease))(t)))); err != Code("CONTEXT_LEASE_CORRUPT") {
		t.Fatal(err)
	}
}
