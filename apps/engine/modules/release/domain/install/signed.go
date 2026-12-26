package install

import (
	"github.com/legrch/farol/apps/engine/modules/release/domain/check"
	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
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
// elsewhere; an unsigned baseline is compared by AdoptedBaseline.
func (r SignedRecords) Judge(pin publisher.Pin, at SignedPlace, candidate Manifest) SignedRefusal {
	switch {
	case candidate.TeamID == "" && (pin.Set() || r.signed()):
		return PublisherLost
	case candidate.TeamID == "":
		return ""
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

// signed is whether a signed copy was here. A record that cannot be read counts
// as one.
func (r SignedRecords) signed() bool {
	return r.Publisher.Present || r.Baseline.Present && !r.Unsigned()
}

// Unsigned is whether there is a baseline of the older form, which says what an
// unsigned copy was. AdoptedBaseline reads the rest of it.
func (r SignedRecords) Unsigned() bool {
	fields, ok := object(r.Baseline.Data, []string{"schema"}, []string{"slot", "userData", "manifest", "adoptedAt"})
	schema, named := text(fields, "schema")
	return ok && named && schema == unsignedBaseline
}

func (r SignedRecords) publisherOf(pin publisher.Pin, at SignedPlace) bool {
	fields, ok := texts(r.Publisher.Data, "schema", "slot", "userData", "teamId", "bundleId", "version", "buildVersion")
	return ok && fields["schema"] == publisherRecord && here(fields, at) && trusted(fields, pin) &&
		StableVersion(fields["version"]) && BuildVersion(fields["buildVersion"])
}

// signedValues is the measured build of a baseline that a signed copy wrote.
func signedValues(raw []byte, pin publisher.Pin, at SignedPlace) (map[string]string, bool) {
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
		digest(fields["buildId"]) && digest(fields["sourceTreeDigest"]) && digest(fields["artifactSha256"])
}

func here(fields map[string]string, at SignedPlace) bool {
	return at.Slot != "" && fields["slot"] == at.Slot && at.Profile != "" && fields["userData"] == at.Profile
}

func trusted(fields map[string]string, pin publisher.Pin) bool {
	return pin.Trusts(fields["teamId"]) && fields["bundleId"] == publisher.BundleID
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
