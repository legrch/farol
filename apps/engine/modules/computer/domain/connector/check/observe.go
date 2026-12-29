package check

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// CheckCorrelation is the Go-side receipt digest of one confirmed check: the
// SHA-256 of the JSON correlation of its parent, scope digest, check ID, the
// digest of the Go proof and the runtime.
func CheckCorrelation(parentID, scopeDigest, checkID, proofDigest, runtimeID string) (string, error) {
	raw, err := json.Marshal(struct {
		ParentID      string `json:"parentOperationId"`
		ScopeDigest   string `json:"scopeDigest"`
		CheckID       string `json:"checkId"`
		GoProofDigest string `json:"goProofDigest"`
		RuntimeID     string `json:"runtimeId"`
	}{parentID, scopeDigest, checkID, proofDigest, runtimeID})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// ObserveStatus decides what one successful verification observation does
// to a slot's armed status check. Only the slot's own socket acknowledges,
// and only an armed check: with its exact ID, or argument-free once its own
// Send was recorded and while nothing is acknowledged yet, because a call
// before that Send cannot be this check's prompt. A wrong or old ID never
// acknowledges. The trusted host observation never acknowledges; it echoes
// only the acknowledged armed ID it asks for. echo is nil when the
// observation carries no check ID.
func ObserveStatus(expected, acknowledged string, sendRecorded, socket bool, query *string) (acknowledge bool, echo *string) {
	if socket && expected != "" &&
		(query == nil && sendRecorded && acknowledged == "" || query != nil && *query == expected) {
		value := expected
		return true, &value
	}
	if !socket && query != nil && acknowledged == *query && *query == expected {
		value := acknowledged
		return false, &value
	}
	return false, nil
}
