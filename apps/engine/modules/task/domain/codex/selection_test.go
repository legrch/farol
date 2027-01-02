package codex

import (
	"slices"
	"testing"
)

func TestListingExpandsOnlyPrefixedNamesInOrder(t *testing.T) {
	listing := Listing{
		Directory: "/versions",
		Prefix:    "v",
		Suffix:    "bin/codex",
		Source:    SourceNPM,
	}
	names := []string{"v2", ".DS_Store", "system", "v10", "v/../x"}
	got := listing.Expand(names)
	want := []Place{{
		Path:   "/versions/v10/bin/codex",
		Source: SourceNPM,
	}, {
		Path:   "/versions/v2/bin/codex",
		Source: SourceNPM,
	}}
	if !slices.Equal(got, want) || names[0] != "v2" {
		t.Fatal(got, names)
	}
}

func TestJudgeOffersOnlyOpenAI(t *testing.T) {
	identity := Identity{
		Size:   7,
		Digest: "d",
	}
	signed := Judge(Place{Path: "/p"}, "/c", identity, Inspection{
		Verified: true,
		Trusted:  true,
	})
	other := Judge(Place{Path: "/p"}, "/c", identity, Inspection{
		Verified: true,
		Team:     "OTHER",
	})
	if signed.Verdict != Offer || signed.Bytes != 7 || signed.Digest != "d" || signed.Identity != identity || other.Verdict != OwnerChoice {
		t.Fatal(signed, other)
	}
	refused := Refuse(Place{Path: "/p"}, "/c", Changed)
	if refused.Verdict != Refused || refused.Origin != UnknownOrigin || refused.Bytes >= 0 || refused.Digest != "" {
		t.Fatal(refused)
	}
}

func TestChooseKeepsTheStrongestProofOfOneFileAndOrdersByVerdict(t *testing.T) {
	found := []Candidate{
		{Path: "/refused", Verdict: Refused},
		{Path: "/a", Digest: "1", Verdict: OwnerChoice},
		{Path: "/b", Digest: "2", Verdict: OwnerChoice},
		{Path: "/a2", Digest: "1", Verdict: Offer},
		{Path: "/b2", Digest: "2", Verdict: Refused},
		{Path: "/refused", Verdict: Refused},
	}
	var paths []string
	for _, candidate := range Choose(found) {
		paths = append(paths, candidate.Path)
	}
	if !slices.Equal(paths, []string{"/a2", "/b", "/refused"}) {
		t.Fatal(paths)
	}
}
