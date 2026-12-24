package connector

import (
	"math"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// receiptMembers are the members of a verification receipt in the order the
// desktop hashes them, each with what it must hold.
var receiptMembers = []struct {
	name  string
	valid func(any) bool
}{
	{"ownerId", receiptName}, {"sessionId", receiptName}, {"taskId", receiptName},
	{"taskEpoch", receiptNumber}, {"participantId", receiptName}, {"turnId", receiptName},
	{"generation", receiptNumber},
	{"schema", func(v any) bool { return v == 1.0 }},
	{"challengeSha256", receiptSum}, {"callIdSha256", receiptSum}, {"workspaceId", receiptName},
	{"operation", func(v any) bool { return v == "workspace.list" }},
	{"entryCount", func(v any) bool { return receiptNumber(v) && v.(float64) <= 500 }},
	{"truncated", func(v any) bool { _, ok := v.(bool); return ok }},
	{"recordedAt", receiptTime},
}

// ReceiptText reads the bytes of a verification receipt as the desktop read
// their text, and answers it as the desktop wrote it again for a digest; false
// where it is not one.
func ReceiptText(raw []byte) ([]byte, bool) {
	value, err := document.Decode(document.Replaced(raw))
	object, ok := value.(*document.Object)
	if err != nil || !ok || len(object.Keys()) != len(receiptMembers) {
		return nil, false
	}
	pairs := make([]document.Pair, 0, len(receiptMembers))
	for _, member := range receiptMembers {
		held, present := object.Member(member.name)
		if !present || !member.valid(held) {
			return nil, false
		}
		pairs = append(pairs, document.Pair{Key: member.name, Value: held})
	}
	return document.Compact(document.New(pairs...)), true
}

func receiptName(v any) bool {
	text, ok := v.(string)
	length := document.Units(text)
	return ok && length >= 1 && length <= 120
}

func receiptNumber(v any) bool {
	number, ok := v.(float64)
	return ok && number >= 0 && number <= 1<<53-1 && number == math.Trunc(number)
}

func receiptSum(v any) bool {
	text, ok := v.(string)
	return ok && ValidDigest(text)
}

// receiptTime is a time spelled as toISOString spells it.
func receiptTime(v any) bool {
	text, ok := v.(string)
	return ok && document.CanonicalTime(text)
}
