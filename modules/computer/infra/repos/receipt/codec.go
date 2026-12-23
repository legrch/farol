package receipt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"

	domain "github.com/legrch/farol/modules/computer/domain/receipt"
	"github.com/legrch/farol/pkg/ipc"
)

// whole is the largest integer the TypeScript reader accepts.
const whole = 1<<53 - 1

// decode accepts exactly the fields of a receipt, by their spelling, each of
// its own type.
func decode(raw []byte) (domain.Receipt, bool) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 15 {
		return domain.Receipt{}, false
	}
	ok := true
	text := func(name string) string {
		value, is := fields[name].(string)
		ok = ok && is
		return value
	}
	number := func(name string) int64 {
		value, is := fields[name].(float64)
		if !is || value != math.Trunc(value) || value < 0 || value > whole {
			ok = false
			return 0
		}
		return int64(value)
	}
	truncated, is := fields["truncated"].(bool)
	value := domain.Receipt{
		OwnerID: text("ownerId"), SessionID: text("sessionId"), TaskID: text("taskId"),
		TaskEpoch: number("taskEpoch"), ParticipantID: text("participantId"),
		TurnID: text("turnId"), Generation: number("generation"),
		Schema: int(number("schema")), ChallengeSHA256: text("challengeSha256"),
		CallIDSHA256: text("callIdSha256"), WorkspaceID: text("workspaceId"),
		Operation: text("operation"), EntryCount: int(number("entryCount")),
		Truncated: truncated, RecordedAt: text("recordedAt"),
	}
	return value, ok && is && value.Valid()
}

func digest(value any) (string, error) {
	raw, err := ipc.Stringify(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Seal digests the receipt that was there, and then the whole proof, over the
// text the TypeScript digests.
func (r *Repo) Seal(proof domain.Proof, prior *domain.Receipt) (domain.Proof, error) {
	var previous *string
	if prior != nil {
		sum, err := digest(prior)
		if err != nil {
			return domain.Proof{}, err
		}
		proof.PriorReceiptDigest, previous = sum, &sum
	}
	sum, err := digest(struct {
		Schema             int     `json:"schema"`
		ParentOperationID  string  `json:"parentOperationId"`
		EffectID           string  `json:"effectId"`
		RootDevice         string  `json:"rootDevice"`
		RootInode          string  `json:"rootInode"`
		PriorReceiptDigest *string `json:"priorReceiptDigest"`
		Readback           string  `json:"readback"`
	}{1, proof.ParentOperationID, proof.EffectID, proof.RootDevice, proof.RootInode, previous, proof.Readback})
	if err != nil {
		return domain.Proof{}, err
	}
	proof.Digest = sum
	return proof, nil
}
