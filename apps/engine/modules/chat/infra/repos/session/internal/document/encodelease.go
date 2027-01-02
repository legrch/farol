package document

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	leaseKind = "context_admission_lease"
	LeaseCode = "CONTEXT_LEASE"
)

const tokenLength = 32

// Lease names the process that holds the admission of one session.
type Lease struct {
	ProcessID         int64
	ProcessInstanceID string
	Token             string
}

func EncodeLease(lease Lease) ([]byte, error) {
	return line(LeaseCode, leaseKind,
		codec.Member{
			Name:  "processId",
			Value: float64(lease.ProcessID),
		},
		codec.Member{
			Name:  "processInstanceId",
			Value: lease.ProcessInstanceID,
		},
		codec.Member{
			Name:  "token",
			Value: lease.Token,
		})
}

// Hexadecimal reports whether s is length lowercase hexadecimal bytes.
func Hexadecimal(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func DecodeLease(value any) (Lease, error) {
	f, ok := wrapped(value, leaseKind, "processId", "processInstanceId", "token")
	var lease Lease
	var valid [2]bool
	if ok {
		lease.ProcessID, valid[0] = session.Positive(f["processId"])
		lease.ProcessInstanceID, _ = f["processInstanceId"].(string)
		lease.Token, valid[1] = session.Text(f["token"], tokenLength)
		_, short := session.Text(f["token"], tokenLength-1)
		ok = valid == [2]bool{true, true} && !short && Hexadecimal(lease.ProcessInstanceID, tokenLength)
	}
	if !ok {
		return Lease{}, fault(value, LeaseCode)
	}
	return lease, nil
}
