package install

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/release/domain/check"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// The two records of a signed profile, in its installed-updates. An unsigned copy
// has its baseline in the first file too, in the older form.
const (
	BaselineFile  = "adopted-baseline.json"
	PublisherFile = "publisher.json"

	unsignedBaseline = "farol.adopted-baseline/1"
	signedBaseline   = "farol.adopted-baseline/2"
	publisherRecord  = "farol.publisher/1"
)

// SignedFile is one of the records as it lies on disk. One that is there and
// could not be read is Present and has no Data.
type SignedFile struct {
	Present bool
	Data    []byte
}

// SignedRecords is what a profile remembers of the publisher of its copies.
type SignedRecords struct{ Baseline, Publisher SignedFile }

// SignedPlace is the installation that asks, as the records name it.
type SignedPlace struct{ Slot, Profile string }

// SignedRefusal is why a package may not follow in a profile; it is empty when it
// may. Nothing is decided from which one it is.
type SignedRefusal string

// The reasons of a refusal.
const (
	// PublisherUnpinned is a signed package before a team is pinned.
	PublisherUnpinned SignedRefusal = "publisher_unpinned"
	// PublisherForeign is a package of another team.
	PublisherForeign SignedRefusal = "publisher_foreign"
	// PublisherLost is an unsigned package after a signed one.
	PublisherLost SignedRefusal = "publisher_lost"
	// PublisherUnconfirmed is a record that cannot be read, or is of another
	// installation or publisher.
	PublisherUnconfirmed SignedRefusal = "publisher_unconfirmed"
	// PublisherPassed is a package that the recorded build does not let follow.
	PublisherPassed SignedRefusal = "publisher_passed"
)

// Judge says whether the candidate may follow in this profile. It is the one
// rule of who may come after a signed copy, for the running application and for
// the installer. Whether the package really is what its manifest says is proven
// elsewhere; the baseline that an unsigned package finds, and one of the older
// form, are compared by AdoptedBaseline.
func (r SignedRecords) Judge(pin signature.Pin, at SignedPlace, candidate Manifest) SignedRefusal {
	switch {
	case candidate.TeamID == "" && (pin.Set() || r.signed()):
		return PublisherLost
	case candidate.TeamID == "":
		return ""
	case at.Slot == "" || at.Profile == "":
		return PublisherUnconfirmed
	case !pin.Set():
		return PublisherUnpinned
	case !pin.Trusts(candidate.TeamID):
		return PublisherForeign
	case r.Publisher.Present && !r.publisherOf(pin, at):
		return PublisherUnconfirmed
	case !r.Baseline.Present || r.Unsigned():
		return ""
	}
	baseline, ok := signedValues(r.Baseline.Data, pin, at)
	if !ok {
		return PublisherUnconfirmed
	}
	if !follows(baseline, candidate) {
		return PublisherPassed
	}
	return ""
}

// signed is whether something says that a signed copy was here. Its first start
// writes publisher.json before anything else and nothing removes that file, so it
// counts in any state. A baseline counts when it is a JSON object of any form but
// the older one. One that cannot be read says nothing: an unsigned copy damages
// its own too.
func (r SignedRecords) signed() bool {
	fields, ok := members(r.Baseline.Data)
	return r.Publisher.Present || ok && !older(fields)
}

// Unsigned is whether there is a baseline of the older form, which says what an
// unsigned copy was. AdoptedBaseline reads the rest of it.
func (r SignedRecords) Unsigned() bool {
	fields, ok := members(r.Baseline.Data)
	return ok && older(fields)
}

// members is a JSON object as the desktop's reader takes it, half a surrogate
// included: what one reader calls evidence, the other may not call damage.
func members(raw []byte) (map[string]json.RawMessage, bool) {
	var value map[string]json.RawMessage
	ok := utf8.Valid(raw) && json.Unmarshal(raw, &value) == nil && value != nil && !check.RepeatedKey(raw)
	return value, ok
}

// older is the closed envelope of the older form, with no member it did not have.
func older(fields map[string]json.RawMessage) bool {
	for key := range fields {
		switch key {
		case "schema", "slot", "userData", "manifest", "adoptedAt":
		default:
			return false
		}
	}
	schema, _ := text(fields, "schema")
	return schema == unsignedBaseline
}

func (r SignedRecords) publisherOf(pin signature.Pin, at SignedPlace) bool {
	fields, ok := texts(r.Publisher.Data, "schema", "slot", "userData", "teamId", "bundleId", "version", "buildVersion")
	return ok && fields["schema"] == publisherRecord && here(fields, at) && trusted(fields, pin) &&
		StableVersion(fields["version"]) && BuildVersion(fields["buildVersion"])
}

// signedValues is the measured build of a baseline that a signed copy wrote.
func signedValues(raw []byte, pin signature.Pin, at SignedPlace) (map[string]string, bool) {
	whole, ok := object(raw, []string{"schema", "slot", "userData", "version", "buildVersion", "buildId", "sourceCommit", "sourceTreeDigest", "artifactSha256", "publisher", "adoptedAt"}, nil)
	if !ok {
		return nil, false
	}
	by, ok := texts(whole["publisher"], "teamId", "bundleId")
	if !ok || !trusted(by, pin) {
		return nil, false
	}
	delete(whole, "publisher")
	fields := make(map[string]string, len(whole))
	for key := range whole {
		if fields[key], ok = text(whole, key); !ok {
			return nil, false
		}
	}
	return fields, fields["schema"] == signedBaseline && here(fields, at) && check.Fits(fields["adoptedAt"], 0, 64) &&
		StableVersion(fields["version"]) && BuildVersion(fields["buildVersion"]) && HexString(fields["sourceCommit"], 40) &&
		digest.Valid(fields["buildId"]) && digest.Valid(fields["sourceTreeDigest"]) && digest.Valid(fields["artifactSha256"])
}

func here(fields map[string]string, at SignedPlace) bool {
	return at.Slot != "" && fields["slot"] == at.Slot && at.Profile != "" && fields["userData"] == at.Profile
}

func trusted(fields map[string]string, pin signature.Pin) bool {
	return pin.Trusts(fields["teamId"]) && fields["bundleId"] == signature.BundleID
}

// texts is an object that has exactly these keys, all of them strings.
func texts(raw []byte, keys ...string) (map[string]string, bool) {
	fields, ok := object(raw, keys, nil)
	if !ok {
		return nil, false
	}
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		if values[key], ok = text(fields, key); !ok {
			return nil, false
		}
	}
	return values, true
}
