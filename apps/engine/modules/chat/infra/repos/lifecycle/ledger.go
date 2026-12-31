package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// PlanHead is the exact original image and browser-source revision an operation
// was reserved against. It is not account or delivery admission.
type PlanHead struct {
	Scope             journal.Scope
	Revision          uint64
	PublicationDigest string
}

// PlanOutcome is a closed bounded remote fact. Delivery withdrawal does not
// erase an observed completion. A reservation without Outcome remains unknown;
// canonical stored bytes never authorize replay or recovery.
type PlanOutcome struct {
	State          string
	ResponseDigest string
	Code           string
	HTTPStatus     int
}

// planRecord holds only hashes of the original operation, binding, request and
// complete detached source/selection witness. No prompt, answer, token, account
// value or provider diagnostic belongs to this journal. Nothing reserves a plan
// any more: a journal that holds one is read, checked and kept as it is.
type planRecord struct {
	Source                                                      PlanHead
	OperationDigest, BindingDigest, IntentDigest, WitnessDigest string
	Outcome                                                     *PlanOutcome `json:",omitempty"`
}

func planHash(raw []byte) string {
	v := sha256.Sum256(raw)
	return hex.EncodeToString(v[:])
}

func validPlan(v planRecord, value record) bool {
	return v.Source.Scope == value.Scope && v.Source.Revision <= uint64(len(value.Writes)) && hexdigest.Valid(v.Source.PublicationDigest) && hexdigest.Valid(v.OperationDigest) && hexdigest.Valid(v.BindingDigest) && hexdigest.Valid(v.IntentDigest) && hexdigest.Valid(v.WitnessDigest) && (v.Outcome == nil || validPlanOutcome(*v.Outcome))
}
func validPlanOutcome(o PlanOutcome) bool {
	if o.HTTPStatus < 0 || o.HTTPStatus > 599 || (o.HTTPStatus > 0 && o.HTTPStatus < 100) || (o.ResponseDigest != "" && !hexdigest.Valid(o.ResponseDigest)) {
		return false
	}
	if o.State == "completed" {
		return o.ResponseDigest != "" && o.Code == ""
	}
	if o.State != "not_sent" && o.State != "unknown" && o.State != "failed" {
		return false
	}
	switch o.Code {
	case "INFERENCE_INVALID", "INFERENCE_WITHDRAWN", "INFERENCE_CREDENTIAL_UNAVAILABLE", "INFERENCE_SCOPE_MISSING", "INFERENCE_CANCELLED", "INFERENCE_CREDENTIAL_REFRESH_UNKNOWN", "INFERENCE_PROVIDER_PROTOCOL", "INFERENCE_HTTP_REJECTED", "INFERENCE_MODEL_DENIED", "INFERENCE_USAGE_LIMITED", "INFERENCE_CREDENTIAL_REJECTED", "INFERENCE_TRANSPORT_UNKNOWN", "INFERENCE_STREAM_INVALID", "INFERENCE_STREAM_LIMIT", "INFERENCE_STREAM_INCOMPLETE", "INFERENCE_PROVIDER_FAILED", "INFERENCE_PROVIDER_REFUSED":
		return true
	}
	return false
}

func validatePlans(value record, limits Limits, browser map[string]turn.TurnBinding) error {
	if len(value.Plans) == 0 {
		return nil
	}
	// Original retirement/successor policies know browser-only metadata. They must
	// not silently discard consumed plan operations, even completed ones.
	if value.Version != 3 || value.Retirement != nil {
		return Invalid
	}
	count := len(value.Writes) + len(value.Plans)
	used := make(map[string]bool, len(browser)+len(value.Plans))
	for operation := range browser {
		used[planHash([]byte(operation))] = true
	}
	for _, v := range value.Plans {
		if !validPlan(v, value) || used[v.OperationDigest] {
			return Invalid
		}
		used[v.OperationDigest] = true
		if v.Outcome != nil {
			count++
		}
	}
	if count > limits.Records {
		return Invalid
	}
	return nil
}
