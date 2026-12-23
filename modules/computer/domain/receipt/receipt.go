// Package receipt holds the connector verification receipt of one launch root
// and the one question it answers: is it this connector's answer to this
// challenge, at the Computer generation the settings carry now.
package receipt

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

const (
	// Name is the one receipt file of a launch root.
	Name = "connector-verification-receipt.json"
	// Limit is the largest receipt that is read.
	Limit = 16 * 1024

	Operation = "workspace.list"
)

var (
	ErrRoot    = failure.New(failure.Refused, "CONNECTOR_VERIFICATION_ROOT_INVALID")
	ErrUnsafe  = failure.New(failure.Refused, "CONNECTOR_VERIFICATION_RECEIPT_UNSAFE")
	ErrInvalid = failure.New(failure.Refused, "CONNECTOR_VERIFICATION_RECEIPT_INVALID")
	ErrCleanup = failure.New(failure.Refused, "CONNECTOR_VERIFICATION_CLEANUP_INVALID")
	// ErrMoved says that the root or the receipt is not what the cleanup held.
	// It is a refusal only before the removal.
	ErrMoved = failure.New(failure.Refused, codeDoubtful)

	codeFiles    = "CONNECTOR_VERIFICATION_RECEIPT_UNAVAILABLE"
	codeDoubtful = "CONNECTOR_VERIFICATION_CLEANUP_UNCONFIRMED"
)

// Refused classifies a failure before anything was removed.
func Refused(err error) error {
	var known *failure.Error
	if err == nil || errors.As(err, &known) {
		return err
	}
	return failure.Wrap(failure.Refused, codeFiles, err)
}

// Doubtful classifies a removal that is not proven: the receipt may be gone.
func Doubtful(err error) error {
	if err == nil {
		return nil
	}
	return failure.Wrap(failure.Unknown, codeDoubtful, err)
}

// Receipt is one recorded verification. Field order is the order in the file.
type Receipt struct {
	OwnerID         string `json:"ownerId"`
	SessionID       string `json:"sessionId"`
	TaskID          string `json:"taskId"`
	TaskEpoch       int64  `json:"taskEpoch"`
	ParticipantID   string `json:"participantId"`
	TurnID          string `json:"turnId"`
	Generation      int64  `json:"generation"`
	Schema          int    `json:"schema"`
	ChallengeSHA256 string `json:"challengeSha256"`
	CallIDSHA256    string `json:"callIdSha256"`
	WorkspaceID     string `json:"workspaceId"`
	Operation       string `json:"operation"`
	EntryCount      int    `json:"entryCount"`
	Truncated       bool   `json:"truncated"`
	RecordedAt      string `json:"recordedAt"`
}

var sha = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Timestamp is the one spelling a receipt records time in.
const Timestamp = "2006-01-02T15:04:05.000Z"

// Valid holds the bounds every reader of the file holds.
func (r Receipt) Valid() bool {
	for _, id := range []string{r.OwnerID, r.SessionID, r.TaskID, r.ParticipantID, r.TurnID, r.WorkspaceID} {
		if units := len(utf16.Encode([]rune(id))); units < 1 || units > 120 {
			return false
		}
	}
	at, err := time.ParseInLocation(Timestamp, r.RecordedAt, time.UTC)
	return err == nil && at.Format(Timestamp) == r.RecordedAt &&
		r.Schema == 1 && r.TaskEpoch >= 0 && r.Generation >= 0 &&
		sha.MatchString(r.ChallengeSHA256) && sha.MatchString(r.CallIDSHA256) &&
		r.Operation == Operation && r.EntryCount >= 0 && r.EntryCount <= 500
}

// Verdict says which check refused a receipt. It is for the owner's diagnostics
// and never for the wire: a connector told why would know what to forge next.
type Verdict string

const (
	Attached  Verdict = ""
	Challenge Verdict = "challenge-mismatch"
	Binding   Verdict = "binding-not-current"
	Workspace Verdict = "workspace-not-approved"
	Requested Verdict = "workspace-not-requested"
	Recorded  Verdict = "recorded-at-unreadable"
	Prepared  Verdict = "challenge-time-unreadable"
	Replayed  Verdict = "recorded-before-challenge"
)

// Expectation is what the running connector prepared and what the settings say
// now.
type Expectation struct {
	ChallengeSHA256, PreparedAt string
	ComputerGeneration          int64
	Approved                    []string
	// Workspace is the one an app verification asked for, or empty.
	Workspace string
}

var runtime = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// current holds that the binding names the one participant this product creates
// for a verification, at this generation.
func (r Receipt) current(generation int64) bool {
	id, ok := strings.CutPrefix(r.ParticipantID, "secure-mcp-main-")
	return ok && runtime.MatchString(id) &&
		r.OwnerID == "owner-desktop" &&
		r.SessionID == "secure-mcp-session-"+id &&
		r.TaskID == "secure-mcp-task-"+id &&
		r.TurnID == "secure-mcp-turn-"+id &&
		r.TaskEpoch == generation && r.Generation == generation &&
		r.Operation == Operation
}

// Judge answers Attached only when every check passes. A time that cannot be
// read refuses: the order of challenge and answer is then not established.
func (r Receipt) Judge(e Expectation) Verdict {
	switch {
	case r.ChallengeSHA256 != e.ChallengeSHA256:
		return Challenge
	case !r.current(e.ComputerGeneration):
		return Binding
	case !slices.Contains(e.Approved, r.WorkspaceID):
		return Workspace
	case e.Workspace != "" && r.WorkspaceID != e.Workspace:
		return Requested
	}
	recorded, err := time.ParseInLocation(time.RFC3339Nano, r.RecordedAt, time.UTC)
	if err != nil {
		return Recorded
	}
	prepared, err := time.ParseInLocation(time.RFC3339Nano, e.PreparedAt, time.UTC)
	if err != nil {
		return Prepared
	}
	// A receipt older than its challenge is an earlier one replayed.
	if recorded.UnixMilli() < prepared.UnixMilli() {
		return Replayed
	}
	return Attached
}

// Proof is the evidence that one cleanup left no receipt in the directory it
// held open. Digest covers every other field.
type Proof struct {
	ParentOperationID, EffectID, RootDevice, RootInode string
	// PriorReceiptDigest is empty when there was no receipt.
	PriorReceiptDigest, Readback, Digest string
}

var operationID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Cleanup reports whether the two identities may name a cleanup.
func Cleanup(parent, effect string) bool {
	return operationID.MatchString(parent) && operationID.MatchString(effect)
}
