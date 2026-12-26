package install

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

const signedProfile = "/Users/owner/Library/Application Support/io.github.legrch.farol"

// signedCases is the table that the desktop reads too.
type signedCases struct {
	Team     string
	Manifest map[string]any
	Records  []struct {
		Name                string
		Signed, Confirmed   bool
		Baseline, Publisher *string
	}
	Manifests []struct {
		Name string
		Read bool
		Set  map[string]any
		Drop string
	}
}

func loadSigned(t *testing.T) signedCases {
	t.Helper()
	data, err := os.ReadFile("../../../../../../tests/fixtures/release-signed-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	whole := strings.NewReplacer("<bundle>", signature.BundleID, "<product>", "Farol").Replace(string(data))
	var cases signedCases
	if err := json.Unmarshal([]byte(whole), &cases); err != nil || len(cases.Records) < 30 || len(cases.Manifests) < 9 {
		t.Fatal("the table is not whole", err)
	}
	return cases
}

func signedFile(text *string) SignedFile {
	if text == nil {
		return SignedFile{}
	}
	return SignedFile{Present: true, Data: []byte(strings.NewReplacer("<slot>", Slot, "<profile>", signedProfile).Replace(*text))}
}

var (
	signedHere = SignedPlace{Slot: Slot, Profile: signedProfile}
	// signedNext follows every build of the table.
	signedNext = Manifest{TeamID: "TESTTEAM00", Version: "1.0.1", BuildVersion: "101", BuildID: strings.Repeat("3", 64), ArtifactSha256: strings.Repeat("4", 64)}
)

func TestSharedSignedRecords(t *testing.T) {
	cases := loadSigned(t)
	unsigned := signedNext
	unsigned.TeamID = ""
	for _, row := range cases.Records {
		t.Run(row.Name, func(t *testing.T) {
			records := SignedRecords{Baseline: signedFile(row.Baseline), Publisher: signedFile(row.Publisher)}
			want := map[bool]SignedRefusal{true: "", false: PublisherUnconfirmed}[row.Confirmed]
			if got := records.Judge(signature.Of(cases.Team), signedHere, signedNext); got != want {
				t.Errorf("a signed package: %q, want %q", got, want)
			}
			want = map[bool]SignedRefusal{true: PublisherLost, false: ""}[row.Signed]
			if got := records.Judge(signature.Pin{}, signedHere, unsigned); got != want {
				t.Errorf("an unsigned package: %q, want %q", got, want)
			}
			if got := records.Judge(signature.Of(cases.Team), signedHere, unsigned); got != PublisherLost {
				t.Errorf("an unsigned package in a signed build: %q", got)
			}
			if got := records.Judge(signature.Pin{}, signedHere, signedNext); got != PublisherUnpinned {
				t.Errorf("a signed package without a publisher: %q", got)
			}
		})
	}
}

func TestWhoFollowsASignedBaseline(t *testing.T) {
	cases := loadSigned(t)
	var records SignedRecords
	for _, row := range cases.Records {
		if row.Name == "both records" {
			records = SignedRecords{Baseline: signedFile(row.Baseline), Publisher: signedFile(row.Publisher)}
		}
	}
	same := Manifest{TeamID: cases.Team, Version: "1.0.0", BuildVersion: "100", BuildID: strings.Repeat("a", 64), ArtifactSha256: strings.Repeat("d", 64)}
	for name, test := range map[string]struct {
		next Manifest
		edit func(*Manifest)
		want SignedRefusal
	}{
		"a newer one":                   {signedNext, func(*Manifest) {}, ""},
		"the same one":                  {same, func(*Manifest) {}, ""},
		"the same with another tree":    {same, func(m *Manifest) { m.ArtifactSha256 = strings.Repeat("e", 64) }, PublisherPassed},
		"the same with another build":   {same, func(m *Manifest) { m.BuildID = strings.Repeat("e", 64) }, PublisherPassed},
		"the same with a higher number": {same, func(m *Manifest) { m.BuildVersion = "101" }, PublisherPassed},
		"higher version, equal build":   {signedNext, func(m *Manifest) { m.BuildVersion = "100" }, PublisherPassed},
		"lower version, higher build":   {signedNext, func(m *Manifest) { m.Version = "0.9.9" }, PublisherPassed},
		"another team":                  {signedNext, func(m *Manifest) { m.TeamID = "OTHERTEAM0" }, PublisherForeign},
		"no team":                       {signedNext, func(m *Manifest) { m.TeamID = "" }, PublisherLost},
	} {
		test.edit(&test.next)
		if got := records.Judge(signature.Of(cases.Team), signedHere, test.next); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

// A publisher that cannot be read counts, a baseline does not; neither is taken
// for absent by a signed package.
func TestARecordThatCannotBeRead(t *testing.T) {
	unread := SignedFile{Present: true}
	for want, records := range map[SignedRefusal]SignedRecords{"": {Baseline: unread}, PublisherLost: {Publisher: unread}} {
		if got := records.Judge(signature.Pin{}, signedHere, candidate()); got != want {
			t.Errorf("%+v, an unsigned package: %q", records, got)
		}
		if got := records.Judge(signature.Of("TESTTEAM00"), signedHere, signedNext); got != PublisherUnconfirmed {
			t.Errorf("%+v, a signed package: %q", records, got)
		}
	}
}

// Half a surrogate is no reason to overlook a signed copy: the desktop reads it.
func TestHalfASurrogateIsEvidence(t *testing.T) {
	records := SignedRecords{Baseline: SignedFile{Present: true, Data: []byte(`{"schema":"farol.adopted-baseline/2","adoptedAt":"\ud800"}`)}}
	if got := records.Judge(signature.Pin{}, signedHere, candidate()); got != PublisherLost {
		t.Errorf("%q", got)
	}
}

func TestASignedPackageNeedsItsPlace(t *testing.T) {
	older := SignedRecords{Baseline: SignedFile{Present: true, Data: []byte(`{"schema":"farol.adopted-baseline/1"}`)}}
	for _, at := range []SignedPlace{{}, {Slot: Slot}, {Profile: signedProfile}} {
		for _, records := range []SignedRecords{{}, older} {
			if got := records.Judge(signature.Of("TESTTEAM00"), at, signedNext); got != PublisherUnconfirmed {
				t.Errorf("%+v, a signed package: %q", at, got)
			}
			if got := records.Judge(signature.Pin{}, at, candidate()); got != "" {
				t.Errorf("%+v, an unsigned package: %q", at, got)
			}
		}
	}
}

func TestSharedSignedManifests(t *testing.T) {
	cases := loadSigned(t)
	pin := signature.Of(cases.Team)
	for _, row := range cases.Manifests {
		t.Run(row.Name, func(t *testing.T) {
			whole := maps.Clone(cases.Manifest)
			maps.Copy(whole, row.Set)
			delete(whole, row.Drop)
			data, err := json.Marshal(whole)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := ManifestValues(data, true, pin); ok != row.Read {
				t.Errorf("as a record: %t", ok)
			}
			m, err := ParseManifest(data, pin)
			ok := err == nil
			if ok {
				_, ok = Values(m, pin)
			}
			if ok != row.Read || ok && m.TeamID != cases.Team {
				t.Errorf("as a package: %t %+v", ok, m)
			}
			if _, err := ParseManifest(data, signature.Pin{}); code(err) != "INSTALL_MANIFEST_INVALID" && row.Read {
				t.Errorf("without a publisher: %v", err)
			}
			if _, ok := ManifestValues(data, true, signature.Pin{}); ok {
				t.Error("read without a publisher")
			}
		})
	}
	// An unsigned release is a record of the past for a signed build, and no package.
	if _, ok := ManifestValues(manifestJSON(t, nil), false, pin); !ok {
		t.Error("an unsigned record is not read any more")
	}
	if _, err := ParseManifest(manifestJSON(t, nil), pin); code(err) != "INSTALL_MANIFEST_INVALID" {
		t.Errorf("an unsigned package in a signed build: %v", err)
	}
}

func TestASignedReceiptIsFollowedByItsTeam(t *testing.T) {
	cases := loadSigned(t)
	pin := signature.Of(cases.Team)
	r := retainedFixture(t)
	receipt := mutate(t, r.saved, func(v map[string]any) {
		signed := v["manifest"].(map[string]any)
		signed["schema"], signed["signing"], signed["notarized"], signed["teamId"] = "farol.github-release/2", "developer-id", true, cases.Team
	})
	saved, ok := ParseSaved(receipt, pin)
	if !ok {
		t.Fatal("the receipt of a signed update is refused")
	}
	next := candidate()
	next.TeamID = cases.Team
	if !CandidateAdmitted(saved, next) || CandidateAdmitted(saved, candidate()) {
		t.Error("not only its own team follows")
	}
	if _, ok := ParseSaved(receipt, signature.Pin{}); ok {
		t.Error("read without a publisher")
	}
	if _, ok := ParseSaved(r.saved, pin); !ok {
		t.Error("the receipt of the last unsigned update is not read any more")
	}
	// The older baseline is that of an unsigned copy and holds no signed release.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(receipt, &fields); err != nil {
		t.Fatal(err)
	}
	baseline := []byte(`{"schema":"farol.adopted-baseline/1","slot":"` + Slot + `","userData":"` + signedProfile + `","manifest":` + string(fields["manifest"]) + `,"adoptedAt":""}`)
	if AdoptedBaseline(baseline, signedProfile, next) {
		t.Error("an unsigned baseline names a signed release")
	}
}
