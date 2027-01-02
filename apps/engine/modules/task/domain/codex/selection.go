package codex

import (
	"slices"
	"strings"
)

// Source is the kind of place a candidate was found in.
type Source string

const (
	SourceChatGPTApp Source = "chatgpt-app"
	SourceCodexApp   Source = "codex-app"
	SourceHomebrew   Source = "homebrew"
	SourceNPM        Source = "npm-global"
)

// Place is one fixed path that may hold a Codex.
type Place struct {
	Path   string
	Source Source
}

// Listing is one directory that is listed once: each entry whose name starts
// with Prefix may hold a Codex at Suffix below it. Nothing is walked.
type Listing struct {
	Directory string
	Prefix    string
	Suffix    string
	Source    Source
}

// Places are everywhere discovery looks.
type Places struct {
	Fixed    []Place
	Listings []Listing
}

// Entry is what a place's name is, without following it.
type Entry uint8

const (
	// Absent is a place that holds nothing; it is not a refusal.
	Absent Entry = iota
	// Named is a regular file or a symbolic link.
	Named
	// Other is anything else.
	Other
)

// Expand adds each listed entry of one listing, in name order.
func (l Listing) Expand(names []string) []Place {
	kept := slices.Clone(names)
	slices.Sort(kept)
	var places []Place
	for _, name := range kept {
		if strings.HasPrefix(name, l.Prefix) && !strings.Contains(name, "/") {
			places = append(places, Place{
				Path:   l.Directory + "/" + name + "/" + l.Suffix,
				Source: l.Source,
			})
		}
	}
	return places
}

// Verdict says what may be done with a candidate without asking the owner.
type Verdict string

const (
	Offer       Verdict = "offer"
	OwnerChoice Verdict = "needs-owner-choice"
	Refused     Verdict = "refused"
)

var ranks = map[Verdict]int{
	Offer:       0,
	OwnerChoice: 1,
	Refused:     2,
}

// Candidate is one found file and what was proven about it. Bytes is negative
// when the size is not known. Identity is the reading that was judged, zero for
// a refused file.
type Candidate struct {
	Requested string
	Path      string
	Source    Source
	Bytes     int64
	Digest    string
	Origin    Origin
	Verdict   Verdict
	Refusal   Refusal
	Identity  Identity
}

// Discovery is what a search offered and everywhere that was looked at.
// Incomplete says that some place was not judged in time: what is not here may
// exist.
type Discovery struct {
	Candidates []Candidate
	Searched   []string
	Incomplete bool
}

// Refuse is the candidate that is not offered at all.
func Refuse(place Place, path string, reason Refusal) Candidate {
	return Candidate{
		Requested: place.Path,
		Path:      path,
		Source:    place.Source,
		Bytes:     -1,
		Origin:    UnknownOrigin,
		Verdict:   Refused,
		Refusal:   reason,
	}
}

// Judge is the candidate whose bytes and signature were read. Only an
// OpenAI-signed file is offered; every other one needs the owner.
func Judge(place Place, path string, identity Identity, inspection Inspection) Candidate {
	origin := Classify(inspection)
	verdict := OwnerChoice
	if origin == SignedByOpenAI {
		verdict = Offer
	}
	return Candidate{
		Requested: place.Path,
		Path:      path,
		Source:    place.Source,
		Bytes:     identity.Size,
		Digest:    identity.Digest,
		Origin:    origin,
		Verdict:   verdict,
		Identity:  identity,
	}
}

// Choose shows one candidate for each distinct file, keeps the strongest proof
// of it at its first position, and puts the offered ones first.
func Choose(found []Candidate) []Candidate {
	seen := map[string]int{}
	chosen := make([]Candidate, 0, len(found))
	for _, candidate := range found {
		key := "path:" + candidate.Path
		if candidate.Digest != "" {
			key = "sha256:" + candidate.Digest
		}
		at, known := seen[key]
		if !known {
			seen[key] = len(chosen)
			chosen = append(chosen, candidate)
		} else if ranks[candidate.Verdict] < ranks[chosen[at].Verdict] {
			chosen[at] = candidate
		}
	}
	slices.SortStableFunc(chosen, func(a, b Candidate) int { return ranks[a.Verdict] - ranks[b.Verdict] })
	return chosen
}
