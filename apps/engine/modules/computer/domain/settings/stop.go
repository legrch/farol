package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// The one-shot stopped publication of the original durable stop operation.

var hexDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Selection names the exact document a stop was authorized over.
type Selection struct {
	EffectID                                string
	ExpectedRevision                        uint64
	ExpectedDigest                          string
	ComputerGeneration, ConnectorGeneration uint64
	ConsentDigest                           string
}

// DocumentDigest is the digest of the whole document, as the stop plan binds it.
func DocumentDigest(d *document.Object) string {
	sum := sha256.Sum256(document.Compact(d))
	return hex.EncodeToString(sum[:])
}

// ConsentDigest identifies the owner's own choices in a document.
func ConsentDigest(d *document.Object) string {
	computer, _, err := saved(d)
	if err != nil {
		return ""
	}
	return approval.Digest(computer)
}

// Selects reports that the selection still names these settings exactly.
func (s Selection) Selects(d *document.Object) bool {
	return hexDigest.MatchString(s.ExpectedDigest) && hexDigest.MatchString(s.ConsentDigest) &&
		d.Count("revision") == s.ExpectedRevision &&
		d.Count("computer.generation") == s.ComputerGeneration &&
		d.Count("connectors.secureMcp.generation") == s.ConnectorGeneration &&
		DocumentDigest(d) == s.ExpectedDigest && ConsentDigest(d) == s.ConsentDigest
}

// Stopped is the document the selection authorizes: the rule's stopped
// publication of this revision. Stopping may withdraw evidence and never
// changes what the owner approved. false refuses: nothing is written.
func (s Selection) Stopped(original, ruled *document.Object) (*document.Object, bool) {
	if ruled == original {
		return nil, false
	}
	candidate, err := document.Parse(ruled)
	if err != nil || ConsentDigest(candidate) != s.ConsentDigest {
		return nil, false
	}
	return candidate, true
}

// Plan is what the journal must admit before any save.
func (s Selection) Plan(original, candidate *document.Object) journal.StopSettingsPlan {
	number := func(n uint64) string { return strconv.FormatUint(n, 10) }
	return journal.StopSettingsPlan{
		EffectID: s.EffectID, ExpectedRevision: number(original.Count("revision")), ExpectedDigest: s.ExpectedDigest,
		NextRevision: number(candidate.Count("revision")), NextDigest: DocumentDigest(candidate),
		ComputerGeneration: number(s.ComputerGeneration), ConnectorGeneration: number(s.ConnectorGeneration),
		ConsentDigest: s.ConsentDigest,
	}
}

// Matches reports that the bytes read back are exactly the admitted candidate.
func (s Selection) Matches(readback, candidate *document.Object, plan journal.StopSettingsPlan) bool {
	return DocumentDigest(readback) == plan.NextDigest && ConsentDigest(readback) == s.ConsentDigest &&
		readback.Count("revision") == candidate.Count("revision")
}

// Receipt certifies only the save and readback of the admitted plan.
func Receipt(plan journal.StopSettingsPlan) journal.StopSettingsReceipt {
	return journal.StopSettingsReceipt{
		EffectID: plan.EffectID, Revision: plan.NextRevision, DocumentDigest: plan.NextDigest,
		ComputerGeneration: plan.ComputerGeneration, ConnectorGeneration: plan.ConnectorGeneration,
		ConsentDigest: plan.ConsentDigest,
	}
}
